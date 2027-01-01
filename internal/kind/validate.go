package kind

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spechtlabs/sigil/internal/constant"
	"github.com/spechtlabs/sigil/internal/diag"
	"github.com/spechtlabs/sigil/internal/token"
	"github.com/spechtlabs/sigil/internal/types"
)

// namespaceHelp is the hint on a collision between two of the names a
// policy reads bare.
const namespaceHelp = "inputs, host functions, decisions, enums and their values share one namespace; rename one of them"

var identRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Locator maps a validation key to the source span of the thing it names,
// so a kind loaded from a file can report rule violations at the right
// place. The keys are paths into the kind:
//
//	kind                          the header
//	kind.version                  the version number
//	kind.accepts                  the oldest accepted version
//	enum E                        an enum's name
//	enum E.value V                one of its values
//	type T                        a type's name
//	type T.field F                a field's name
//	type T.field F.type           a field's type
//	input I / input I.type        an input's name / type
//	fn F / fn F.result            a function's name / result type
//	fn F.param N                  the Nth parameter's type, from 1
//	decision D / decision D.field F / decision D.field F.type / decision D.field F.default
//	decision D.reason R           a reason's name
//	decision D.reason any         the `any` of an open reason list
//	precedence / precedence.D     the declaration / one name in it
//	precedence D / precedence D.R the scoped declaration / one reason in it
//	exclusive N / exclusive N.M   the Nth exclusive set, from 1 / its Mth outcome
//	collect
//	default / default.reason / default.arg F
//	conflict / conflict.reason / conflict.arg F
//
// A Locator that doesn't know a key returns false, and the diagnostic is
// left without a position.
type Locator func(key string) (start, end token.Pos, ok bool)

type validator struct {
	kind   *Kind
	locate Locator
	errs   diag.ErrorList
}

// Validate checks the rules a kind must satisfy and returns one
// diagnostic per violation, in the order it checks them, or nil when the
// kind is valid. The model doesn't know where it came from, so positions
// come from locate, which may be nil: NewKind panics with the bare
// messages, while a kind-file loader supplies the spans. The diagnostics
// have no File set. [types.Invalid] passes wherever a type is checked,
// since whoever put it there has reported why. Validate doesn't modify k.
func (k *Kind) Validate(locate Locator) diag.ErrorList {
	v := &validator{kind: k, locate: locate}
	v.header()
	v.types()
	v.enums()
	v.inputsAndFuncs()
	v.decisions()
	v.resolution()
	return v.errs
}

// errorf records a violation at the source of key.
func (v *validator) errorf(key, help, format string, args ...any) {
	e := &diag.Error{Msg: fmt.Sprintf(format, args...), Help: help}
	if v.locate != nil {
		if start, end, ok := v.locate(key); ok {
			e.Pos, e.End = start, end
		}
	}
	v.errs = append(v.errs, e)
}

func (v *validator) header() {
	if !isIdent(v.kind.Name) {
		v.errorf("kind", "a kind's name is an identifier, like `DeployApproval`", "invalid kind name %q", v.kind.Name)
	}
	if v.kind.Version < 1 {
		v.errorf("kind.version", "the version is a positive integer that changes when the contract does", "invalid kind version %d", v.kind.Version)
	}
	switch {
	case v.kind.Accepts < 1:
		v.errorf("kind.accepts", "leave `accepts` out to accept every version, or name the oldest version policies may still pin, between 1 and the version",
			"kind %s accepts version %d, but versions start at 1", v.kind.Name, v.kind.Accepts)
	case v.kind.Version >= 1 && v.kind.Accepts > v.kind.Version:
		v.errorf("kind.accepts", "`accepts` names the oldest version policies may still pin, between 1 and the version",
			"kind %s at version %d can't accept version %d", v.kind.Name, v.kind.Version, v.kind.Accepts)
	}
}

// types checks that struct names are unique, unreserved identifiers, that
// fields are unique names with types that resolve, and that no struct
// reaches itself.
func (v *validator) types() {
	seen := map[string]bool{}
	for _, s := range v.kind.Types {
		key := "type " + s.Name
		switch {
		case !isIdent(s.Name):
			v.errorf(key, "a type name is an identifier, like `Service`", "invalid type name %q", s.Name)
		case types.IsReserved(s.Name):
			v.errorf(key, "the built-in type names are reserved; pick another name", "type %q shadows a built-in type", s.Name)
		case seen[s.Name]:
			v.errorf(key, "give each type one declaration", "type %q is declared twice", s.Name)
		}
		seen[s.Name] = true

		fields := map[string]bool{}
		for _, f := range s.Fields {
			fkey := key + ".field " + f.Name
			if !isName(f.Name) {
				v.errorf(fkey, "a field name is an identifier; keywords are allowed", "type %s: invalid field name %q", s.Name, f.Name)
			}
			if fields[f.Name] {
				v.errorf(fkey, "give each field one declaration", "type %s: field %q is declared twice", s.Name, f.Name)
			}
			fields[f.Name] = true
			v.typeResolves(f.Type, fkey+".type", fmt.Sprintf("type %s, field %q", s.Name, f.Name))
		}
	}

	for _, s := range v.kind.Types {
		if path := v.cycle(s, nil); path != nil {
			v.errorf("type "+s.Name, "policies can't loop, so a recursive type could only be read to a fixed depth; model the relation with an id instead",
				"type %s is recursive: %s", s.Name, strings.Join(path, " -> "))
		}
	}
}

// cycle returns the path from s back to itself through struct-typed
// fields, or nil. Each struct only reports the cycle that starts at it.
func (v *validator) cycle(s *types.Struct, path []string) []string {
	if s == nil {
		return nil
	}
	path = append(path, s.Name)
	for _, f := range s.Fields {
		next := structOf(f.Type)
		if next == nil {
			continue
		}
		if next.Name == path[0] {
			return append(path, next.Name)
		}
		if contains(path, next.Name) {
			continue // a cycle that doesn't pass through path[0]; reported from its own start
		}
		if decl := v.kind.Type(next.Name); decl != nil {
			if p := v.cycle(decl, path); p != nil {
				return p
			}
		}
	}
	return nil
}

// structOf returns the struct type inside t, looking through lists, maps
// and optionals, or nil.
func structOf(t types.Type) *types.Struct {
	switch t := t.(type) {
	case *types.Struct:
		return t
	case *types.List:
		return structOf(t.Elem)
	case *types.Map:
		return structOf(t.Value)
	case *types.Optional:
		return structOf(t.Elem)
	}
	return nil
}

func contains(xs []string, x string) bool {
	return slices.Contains(xs, x)
}

// enums checks that enum names are unreserved identifiers no other enum,
// struct type, input, host function or decision has, and that each enum
// declares at least one value, each a plain identifier and declared once.
// An enum's name and its values join the kind's namespace, so a value
// can't be the name of an input, host function, decision or type; two
// enums may share a value.
func (v *validator) enums() {
	seen := map[string]bool{}
	for _, e := range v.kind.Enums {
		key := "enum " + e.Name
		switch {
		case !isIdent(e.Name):
			v.errorf(key, "an enum name is an identifier, like `Tier`", "invalid enum name %q", e.Name)
		case types.IsReserved(e.Name):
			v.errorf(key, "the built-in type names are reserved; pick another name", "enum %q shadows a built-in type", e.Name)
		case seen[e.Name] || v.kind.Type(e.Name) != nil:
			v.errorf(key, "enums and struct types share one namespace; give each type one declaration", "type %q is declared twice", e.Name)
		case v.kind.Input(e.Name) != nil:
			v.errorf(key, namespaceHelp, "enum %q collides with input %q", e.Name, e.Name)
		case v.kind.Func(e.Name) != nil:
			v.errorf(key, namespaceHelp, "enum %q collides with function %q", e.Name, e.Name)
		case v.kind.Decision(e.Name) != nil:
			v.errorf(key, namespaceHelp, "enum %q collides with decision %q", e.Name, e.Name)
		}
		seen[e.Name] = true

		if len(e.Values) == 0 {
			v.errorf(key, "list its values, like `enum "+e.Name+": critical | standard`", "enum %s declares no values", e.Name)
		}
		values := map[string]bool{}
		for _, val := range e.Values {
			vkey := key + ".value " + val
			switch holder := v.holder(val); {
			case !isIdent(val):
				v.errorf(vkey, "a value is a plain identifier, not a keyword", "enum %s: invalid value %q", e.Name, val)
			case values[val]:
				v.errorf(vkey, "declare each value once", "enum %s: value %q is declared twice", e.Name, val)
			case holder != "":
				v.errorf(vkey, namespaceHelp, "enum %s: value %q collides with %s %q", e.Name, val, holder, val)
			}
			values[val] = true
		}
	}
}

// holder names what else in the kind is called name, for a collision
// with an enum value: "input", "function", "decision" or "type", or ""
// when nothing is.
func (v *validator) holder(name string) string {
	k := v.kind
	switch {
	case k.Input(name) != nil:
		return "input"
	case k.Func(name) != nil:
		return "function"
	case k.Decision(name) != nil:
		return "decision"
	case k.Type(name) != nil, k.Enum(name) != nil:
		return "type"
	}
	return ""
}

// isTypeName reports whether name is a built-in type or one the kind
// declares.
func (v *validator) isTypeName(name string) bool {
	return types.IsReserved(name) || v.kind.Type(name) != nil || v.kind.Enum(name) != nil
}

// typeResolves checks that every struct type and enum inside t is
// declared, and that t is well-formed: no nested optionals, no optional
// lists or maps, no decision-typed data, scalar or enum map keys, and no
// enum map values. key locates the type in source; where names it in the
// message. types.Invalid passes: a loader puts it where a name didn't
// resolve, and has already reported that at the name.
func (v *validator) typeResolves(t types.Type, key, where string) {
	switch t := t.(type) {
	case types.Basic:
		if t == types.Decision {
			v.errorf(key, "`decision` values only come from `outcome`; data can't hold them", "%s: type can't be decision", where)
		}
	case *types.List:
		v.typeResolves(t.Elem, key, where)
	case *types.Map:
		if !types.IsKey(t.Key) {
			v.errorf(key, "map keys are scalars or enums, as in Go: bool, int, float, string, duration, timestamp or an enum", "%s: map key type can't be %s", where, t.Key)
		} else {
			v.typeResolves(t.Key, key, where)
		}
		if e, ok := t.Value.(*types.Enum); ok {
			v.errorf(key, "a missing key would read as the zero value, and an enum has none; key the map by the enum instead, or use a list", "%s: map value type can't be enum %s", where, e.Name)
		}
		v.typeResolves(t.Value, key, where)
	case *types.Optional:
		switch t.Elem.(type) {
		case *types.Optional:
			v.errorf(key, "write `?T` with a single `?`", "%s: optional types don't nest", where)
		case *types.List:
			v.errorf(key, "use `list<T>`; an absent list already reads as an empty one", "%s: a list can't be optional", where)
		case *types.Map:
			v.errorf(key, "use `map<K, V>`; an absent map already reads as an empty one", "%s: a map can't be optional", where)
		}
		v.typeResolves(t.Elem, key, where)
	case *types.Struct:
		if v.kind.Type(t.Name) == nil {
			v.errorf(key, "declare it with `type "+t.Name+" { ... }`", "%s: undeclared type %s", where, t.Name)
		}
	case *types.Enum:
		if v.kind.Enum(t.Name) == nil {
			v.errorf(key, "declare it with `enum "+t.Name+": a | b`", "%s: undeclared type %s", where, t.Name)
		}
	default:
		v.errorf(key, "", "%s: invalid type", where)
	}
}

// inputsAndFuncs checks the shared namespace of inputs and host
// functions, and each function's signature.
func (v *validator) inputsAndFuncs() {
	seen := map[string]string{}
	for _, in := range v.kind.Inputs {
		key := "input " + in.Name
		if !isIdent(in.Name) {
			v.errorf(key, "an input name is a plain identifier, not a keyword", "invalid input name %q", in.Name)
		}
		if prev, dup := seen[in.Name]; dup {
			v.errorf(key, namespaceHelp, "input %q collides with %s %q", in.Name, prev, in.Name)
		}
		seen[in.Name] = "input"
		v.typeResolves(in.Type, key+".type", fmt.Sprintf("input %q", in.Name))
	}
	for _, f := range v.kind.Funcs {
		key := "fn " + f.Name
		if !isIdent(f.Name) {
			v.errorf(key, "a function name is a plain identifier, not a keyword", "invalid function name %q", f.Name)
		}
		if prev, dup := seen[f.Name]; dup {
			v.errorf(key, namespaceHelp, "function %q collides with %s %q", f.Name, prev, f.Name)
		}
		seen[f.Name] = "function"
		for i, p := range f.Params {
			v.typeResolves(p, fmt.Sprintf("%s.param %d", key, i+1), fmt.Sprintf("function %s, parameter %d", f.Name, i+1))
		}
		if _, opt := f.Result.(*types.Optional); opt {
			v.errorf(key+".result", "return the zero value and let the policy compare, or return a list", "function %s: the result can't be optional", f.Name)
		} else {
			v.typeResolves(f.Result, key+".result", fmt.Sprintf("function %s, result", f.Name))
		}
	}
}

// decisions checks decision names, which share the namespace of inputs
// and host functions, payload fields and their defaults.
func (v *validator) decisions() {
	if len(v.kind.Decisions) == 0 {
		v.errorf("kind", "declare at least one decision", "kind %s declares no decisions", v.kind.Name)
	}
	seen := map[string]bool{}
	for _, d := range v.kind.Decisions {
		key := "decision " + d.Name
		switch {
		case !isIdent(d.Name):
			v.errorf(key, "a decision name is a plain identifier, not a keyword", "invalid decision name %q", d.Name)
		case seen[d.Name]:
			v.errorf(key, "give each decision one declaration", "decision %q is declared twice", d.Name)
		case v.kind.Input(d.Name) != nil:
			v.errorf(key, namespaceHelp, "decision %q collides with input %q", d.Name, d.Name)
		case v.kind.Func(d.Name) != nil:
			v.errorf(key, namespaceHelp, "decision %q collides with function %q", d.Name, d.Name)
		}
		seen[d.Name] = true

		fields := map[string]bool{}
		for _, f := range d.Fields {
			fkey := key + ".field " + f.Name
			where := fmt.Sprintf("decision %s, field %q", d.Name, f.Name)
			switch {
			case f.Name == "reason":
				v.errorf(fkey, "the reason is the decision's own field, declared as `reason: a | b` with the reasons inline", "%s: reason can't be a payload field", where)
			case !isName(f.Name):
				v.errorf(fkey, "a field name is an identifier; keywords are allowed", "%s: invalid field name", where)
			case fields[f.Name]:
				v.errorf(fkey, "give each field one declaration", "%s: declared twice", where)
			}
			fields[f.Name] = true
			v.typeResolves(f.Type, fkey+".type", where)
			// A nil default with HasDefault set means the source of the kind
			// couldn't produce the value and has reported why.
			if f.HasDefault && f.Default != nil && !constant.Conforms(f.Default, f.Type) {
				v.errorf(fkey+".default", "a default is a constant of the field's type", "%s: default %s is not a %s", where, constant.Format(f.Default), f.Type)
			}
		}
		v.reasons(d, key)
	}
}

// reasons checks a decision's reason set and, when the kind ranks them,
// that the ranking names every declared reason exactly once. A closed
// decision declares at least one reason; an open one may declare none. A
// lone reason can't be spelled like a type: `reason: Tier` reads as
// naming the reasons' type, which the reason can't have, so it's refused
// rather than taken as a reason called Tier.
func (v *validator) reasons(d *Decision, key string) {
	if d == nil {
		return
	}
	switch {
	case len(d.Reasons) == 0 && !d.Open:
		v.errorf(key, "declare at least one reason, like `decision deny { reason: no_rule_matched }`", "decision %s declares no reasons", d.Name)
	case len(d.Reasons) == 1 && !d.Open && v.isTypeName(d.Reasons[0]):
		r := d.Reasons[0]
		help := "list the reasons inline, like `reason: a | b`"
		if e := v.kind.Enum(r); e != nil && len(e.Values) > 0 {
			help = "list the reasons inline, like `reason: " + strings.Join(e.Values, " | ") + "`"
		}
		v.errorf(key+".reason "+r, help, "decision %s: the reason can't name type %s", d.Name, r)
	}
	seen := map[string]bool{}
	for _, r := range d.Reasons {
		rkey := key + ".reason " + r
		switch {
		case !isIdent(r):
			v.errorf(rkey, "a reason is a plain identifier, not a keyword", "decision %s: invalid reason %q", d.Name, r)
		case seen[r]:
			v.errorf(rkey, "declare each reason once", "decision %s: reason %q is declared twice", d.Name, r)
		}
		seen[r] = true
	}
	if len(d.Ranked) == 0 {
		return
	}
	pkey := "precedence " + d.Name
	ranked := map[string]bool{}
	for _, r := range d.Ranked {
		if !seen[r] {
			help := "a scoped precedence ranks the decision's declared reasons"
			if d.Open {
				help += "; a reason a policy declares ranks below all of them"
			}
			v.errorf(pkey+"."+r, help, "precedence %s: names undeclared reason %q", d.Name, r)
		}
		if ranked[r] {
			v.errorf(pkey+"."+r, "list every reason exactly once", "precedence %s: names %q twice", d.Name, r)
		}
		ranked[r] = true
	}
	for _, r := range d.Reasons {
		if !ranked[r] {
			v.errorf(pkey, "list every reason exactly once, highest first", "precedence %s: doesn't name reason %q", d.Name, r)
		}
	}
}

// exclusive checks every exclusive set: at least two outcomes, each a
// declared decision or one of its declared reasons.
func (v *validator) exclusive() {
	for i, set := range v.kind.Exclusive {
		key := fmt.Sprintf("exclusive %d", i+1)
		if len(set) < 2 {
			v.errorf(key, "an exclusive set names at least two outcomes", "exclusive set %d names fewer than two outcomes", i+1)
		}
		for j, o := range set {
			okey := fmt.Sprintf("%s.%d", key, j+1)
			d := v.kind.Decision(o.Decision)
			switch {
			case d == nil:
				v.errorf(okey, "exclusive names the kind's decisions, or one of their reasons", "exclusive: undeclared decision %q", o.Decision)
			case o.Reason != "" && !d.HasReason(o.Reason):
				v.errorf(okey, d.Undeclared(o.Reason), "exclusive: decision %s has no reason %q", d.Name, o.Reason)
			}
		}
	}
}

// resolution checks precedence, collect, the default decision and the
// conflict outcome.
func (v *validator) resolution() {
	k := v.kind
	switch {
	case k.Collect == CollectUnset && len(k.Precedence) > 0:
		v.errorf("precedence", "declare `collect one` to return the highest-ranked decision", "kind %s has precedence but no collect", k.Name)
	case k.Collect == CollectUnset:
		v.errorf("kind", "declare `collect one` with a `precedence`, or `collect all`", "kind %s doesn't declare how many decisions it returns", k.Name)
	case k.Collect == CollectOne && len(k.Precedence) == 0:
		v.errorf("collect", "`collect one` returns the highest-ranked decision; rank them with `precedence deny > review > approve`, highest first", "kind %s collects one decision but has no precedence", k.Name)
	case len(k.Precedence) > 0:
		v.precedence()
	}
	v.exclusive()

	switch {
	case k.Default != nil:
		v.constructor("default", k.Default)
	case k.Collect != CollectAll:
		v.errorf("kind", "declare `default <decision>(reason: <reason>)` for the case where no rule fires", "kind %s has no default decision", k.Name)
	}

	if k.Conflict == nil {
		return
	}
	if k.Collect == CollectAll {
		// Every failed evaluation of a collecting kind returns an empty
		// outcome, since granting something on an error fails open, and a
		// conflict is a failed evaluation.
		v.errorf("conflict", "a collecting kind returns an empty outcome on a conflict, because granting anything on a defect in the policy would fail open; remove `conflict`",
			"kind %s collects all decisions and can't declare a conflict outcome", k.Name)
		return
	}
	v.constructor("conflict", k.Conflict)
}

func (v *validator) precedence() {
	k := v.kind
	seen := map[string]bool{}
	for _, name := range k.Precedence {
		if k.Decision(name) == nil {
			v.errorf("precedence."+name, "precedence lists the declared decisions, highest first", "precedence names undeclared decision %q", name)
		}
		if seen[name] {
			v.errorf("precedence."+name, "list every decision exactly once", "precedence names %q twice", name)
		}
		seen[name] = true
	}
	for _, d := range k.Decisions {
		if !seen[d.Name] {
			v.errorf("precedence", "list every decision exactly once, highest first", "precedence doesn't name decision %q", d.Name)
		}
	}
}

// constructor checks the declaration decl, `default` or `conflict`: a
// declared decision and reason, and a constant of the right type for
// every payload field that has no default of its own. The two follow one
// set of rules because both build an outcome with no rule behind it, so
// there's no rule context to evaluate a payload expression in.
func (v *validator) constructor(decl string, c *Default) {
	what := "the default"
	if decl == "conflict" {
		what = "the conflict outcome"
	}
	d := v.kind.Decision(c.Decision)
	if d == nil {
		v.errorf(decl, what+" constructs one of the kind's decisions", "%s names undeclared decision %q", decl, c.Decision)
		return
	}
	if !d.HasReason(c.Reason) {
		v.errorf(decl+".reason", d.Undeclared(c.Reason), "%s: decision %s has no reason %q", decl, d.Name, c.Reason)
	}
	for name, val := range c.Args {
		f := d.Field(name)
		if f == nil {
			v.errorf(decl+".arg "+name, d.Signature(), "%s: decision %s has no payload field %q", decl, d.Name, name)
			continue
		}
		if !constant.Conforms(val, f.Type) {
			v.errorf(decl+".arg "+name, what+" passes constants of the fields' types", "%s: field %q value %s is not a %s", decl, name, constant.Format(val), f.Type)
		}
	}
	for _, f := range d.Fields {
		if _, given := c.Args[f.Name]; !given && !f.HasDefault {
			v.errorf(decl, d.Signature(), "%s: field %q is required and has no value", decl, f.Name)
		}
	}
}

// isIdent reports whether name is a plain identifier: the right shape and
// not a keyword. Top-level names must be; field names may be keywords.
func isIdent(name string) bool {
	return identRE.MatchString(name) && token.Lookup(name) == token.Ident
}

// isName reports whether name can be a field or payload name, which may
// be spelled like a keyword.
func isName(name string) bool {
	return identRE.MatchString(name)
}
