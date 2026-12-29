package check

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spechtlabs/sigil/internal/ast"
	"github.com/spechtlabs/sigil/internal/constant"
	"github.com/spechtlabs/sigil/internal/kind"
	"github.com/spechtlabs/sigil/internal/types"
)

const (
	// candidateHelp says what a policy can do with candidates.
	candidateHelp = "candidates can only be ranged over with `any`, `all` or `filter`, and read field by field, like `all r in outcome.<decision>: r.<field> ...`"
	// candidateEquality is the help for comparing candidates.
	candidateEquality = "candidates have no equality; compare a field of each, such as `reason`"
	// keyHelp says which types can be map keys.
	keyHelp = "map keys are bool, int, float, string, duration, timestamp or an enum"
	// enumValueHelp says why an enum can't be a map value.
	enumValueHelp = "a missing key would read as the zero value, and an enum has none; key the map by the enum instead, or use a list"
	// reasonField is the name of a constructor's reason argument.
	reasonField = "reason"
)

// expr types x, using hint, when given, to type an empty list or map
// literal or a bare enum value. It records the type of every node it
// visits.
func (c *Checker) expr(x ast.Expr, env *Env, hint types.Type) types.Type {
	return c.record(x, c.exprNode(x, env, hint))
}

func (c *Checker) exprNode(x ast.Expr, env *Env, hint types.Type) types.Type {
	switch x := x.(type) {
	case *ast.BadExpr:
		return types.Invalid
	case *ast.Ident:
		return c.ident(x, env, hint)
	case *ast.BoolLit:
		return types.Bool
	case *ast.IntLit:
		return types.Int
	case *ast.FloatLit:
		return types.Float
	case *ast.StringLit:
		return types.String
	case *ast.DurationLit:
		return types.Duration
	case *ast.Outcome:
		if !env.InAssert {
			c.errorf(x, "a rule that read its own outcome could fire exactly when it doesn't; only `assert` conditions may read it",
				"`outcome` can only be read in an assert condition")
			return types.Invalid
		}
		return &types.List{Elem: types.Decision}
	case *ast.ParenExpr:
		return c.expr(x.X, env, hint)
	case *ast.ListLit:
		return c.list(x, env, hint)
	case *ast.MapLit:
		return c.mapLit(x, env, hint)
	case *ast.UnaryExpr:
		return c.unary(x, env)
	case *ast.BinaryExpr:
		return c.binary(x, env)
	case *ast.SelectorExpr:
		return c.selector(x, env)
	case *ast.IndexExpr:
		return c.index(x, env)
	case *ast.CallExpr:
		return c.call(x, env)
	case *ast.StructLit:
		return c.structLit(x, env)
	case *ast.QuantExpr:
		return c.quant(x, env)
	case *ast.FilterExpr:
		return c.filter(x, env)
	}
	c.errorf(x, "", "unexpected expression %T", x)
	return types.Invalid
}

// ident resolves a name. Host functions aren't values, so a bare function
// name is an error that says how to call it. A name that isn't a local
// name is an enum value when hint is an enum, or an optional one: the
// hint's value of that name, or an error listing what the enum declares.
// Without such a hint, see enumValue.
func (c *Checker) ident(x *ast.Ident, env *Env, hint types.Type) types.Type {
	b, ok := env.Lookup(x.Name)
	if e, isEnum := elemOf(hint).(*types.Enum); isEnum && (!ok || b.Entity == EnumValue) {
		if e.Has(x.Name) {
			return e
		}
		c.errorf(x, constant.EnumHelp(e, x.Name), "%s has no value `%s`", e.Name, x.Name)
		return types.Invalid
	}
	if !ok {
		help := "names come from the kind's inputs, host functions, decisions and enum values, and the document's params, lets and imports"
		if c.kindless != "" {
			help = kindlessHelp
		}
		if closest, ok := env.Closest(x.Name); ok {
			help = fmt.Sprintf("did you mean `%s`?", closest)
		}
		c.errorf(x, help, "unknown name `%s`", x.Name)
		return types.Invalid
	}
	switch b.Entity {
	case EnumValue:
		return c.enumValue(x, b, env)
	case EnumType:
		e := b.Type.(*types.Enum)
		c.errorf(x, fmt.Sprintf("name one of its values, such as `%s.%s`", e.Name, e.Values[0]), "%s is an enum type", e.Name)
		return types.Invalid
	case Function:
		c.errorf(x, fmt.Sprintf("call it with its arguments; it's declared as: %s", b.Func.Signature()),
			"`%s` is a host function, not a value", x.Name)
		return types.Invalid
	case Param:
		c.readParam(x.Name)
	case Let:
		if b.Doc != nil {
			c.info.Reads[x] = Read{Doc: b.Doc.Name, Let: b.Let}
			return b.Type
		}
		// A let read before it's typed is typed now, so declaration order
		// doesn't matter; a let that reaches itself this way is a cycle.
		t := b.Type
		if t == nil {
			t = c.checkLet(x.Name, x)
		}
		if st, ok := c.letStates[x.Name]; ok {
			c.readParam(st.param)
		}
		return t
	case Module:
		c.errorf(x, fmt.Sprintf("read one of its pub lets as `%s.<let>`", x.Name), "`%s` is a module, not a value", x.Name)
		return types.Invalid
	case Invocable:
		c.errorf(x, fmt.Sprintf("invoke it as a statement, `%s(<param>: <value>)`, or read one of its pub lets as `%s.<let>`", x.Name, x.Name),
			"`%s` is an imported policy, not a value", x.Name)
		return types.Invalid
	case DecisionName:
		// A decision's name is a value only where outcome is: an assert
		// condition. Anywhere else it's a constructor that lost its call.
		if !env.InAssert {
			c.errorf(x, fmt.Sprintf("to produce the decision, construct it inside a rule: `when <condition> { %s(reason: <reason>) }`; its bare name is only a value in an assert condition", x.Name),
				"`%s` is a decision, not a value here", x.Name)
			return types.Invalid
		}
	}
	return b.Type
}

// enumValue types a bare enum value whose context doesn't name an enum:
// the one enum that declares it, or an error when several do, since
// nothing says which the author meant. The fix is the qualified form.
func (c *Checker) enumValue(x *ast.Ident, b Binding, env *Env) types.Type {
	if b.Type != nil {
		return b.Type
	}
	enums := env.Kind().EnumsWith(x.Name)
	names := make([]string, len(enums))
	qualified := make([]string, len(enums))
	for i, e := range enums {
		names[i] = e.Name
		qualified[i] = "`" + e.Name + "." + x.Name + "`"
	}
	slices.Sort(names)
	c.errorf(x, "write "+join(qualified, "or"), "`%s` is a value of %s", x.Name, join(names, "and"))
	return types.Invalid
}

// qualifiedEnum types `Tier.critical`, a value named with its enum, which
// needs no context to be typed.
func (c *Checker) qualifiedEnum(x *ast.SelectorExpr, e *types.Enum) types.Type {
	if x.Optional {
		c.errorf(x.Sel, fmt.Sprintf("write `%s.%s`; `?.` reads a field of an optional struct", e.Name, x.Sel.Name), "`%s` isn't optional", e.Name)
		return types.Invalid
	}
	if !e.Has(x.Sel.Name) {
		c.errorf(x.Sel, constant.EnumHelp(e, x.Sel.Name), "%s has no value `%s`", e.Name, x.Sel.Name)
		return types.Invalid
	}
	return e
}

// join joins two or more items for a sentence with conj: "A and B",
// "A, B or C".
func join(items []string, conj string) string {
	return strings.Join(items[:len(items)-1], ", ") + " " + conj + " " + items[len(items)-1]
}

// list types a list literal. With a hint, every element is checked
// against the hinted element type, so a wrong element is reported where
// it is. Without one, the elements must share a type, and an empty
// literal stays untyped for the context to resolve. An element that takes
// its type from context, such as a bare enum value, waits until a sibling
// has set the element type, so `[standard, service.tier]` is a list of
// the tier's enum.
func (c *Checker) list(x *ast.ListLit, env *Env, hint types.Type) types.Type {
	if l, ok := elemOf(hint).(*types.List); ok && l.Elem != nil {
		for _, e := range x.Elems {
			if c.ExprAs(e, env, l.Elem) == types.Invalid {
				return types.Invalid
			}
		}
		return &types.List{Elem: l.Elem}
	}
	var elem types.Type
	var waiting []ast.Expr
	for _, e := range x.Elems {
		if (elem == nil || untyped(elem)) && c.needsHint(e, env) {
			waiting = append(waiting, e)
			continue
		}
		if !c.listElem(x, e, env, &elem) {
			return types.Invalid
		}
	}
	slices.SortStableFunc(waiting, func(a, b ast.Expr) int { return c.need(a, env) - c.need(b, env) })
	for _, e := range waiting {
		if !c.listElem(x, e, env, &elem) {
			return types.Invalid
		}
	}
	return &types.List{Elem: elem}
}

// listElem types element e of the list literal x against the element type
// so far, *elem, which the first typed element sets. It reports whether e
// fits, after reporting why it doesn't.
func (c *Checker) listElem(x *ast.ListLit, e ast.Expr, env *Env, elem *types.Type) bool {
	var sibling types.Type
	if *elem != nil && !untyped(*elem) {
		sibling = *elem
	}
	t := c.expr(e, env, c.hintFor(e, env, sibling))
	switch {
	case t == types.Invalid:
		return false
	case c.looseCandidate(e, t, "a list element"):
		return false
	case *elem == nil || untyped(*elem) && !untyped(t):
		// The first typed element sets the type; empty ones follow it.
		if !c.resolveEarlier(x.Elems, t, "every element of a list has the same type") {
			return false
		}
		*elem = t
	default:
		if _, ok := c.unifyElem(e, t, *elem); !ok {
			return false
		}
	}
	return true
}

// How much an expression depends on its context for its type, from
// least to most. The checker types the operand or element that depends
// least first, and hands its type to the others.
const (
	ownType   = iota // x has a type of its own
	aloneType        // x is an enum value only one enum declares, so the context can only confirm it
	hintType         // x is a value several enums declare, or a name nothing declares
)

// needsHint reports whether x takes its type from context: a bare name
// that isn't a local name, which is an enum value or nothing at all, or a
// list or map literal holding one. An empty literal is typed by context
// too, but through the untyped placeholder unify resolves.
func (c *Checker) needsHint(x ast.Expr, env *Env) bool {
	return c.need(x, env) > ownType
}

// need says how much x depends on its context for its type: ownType,
// aloneType or hintType. A list or map literal depends as much as its
// most dependent part.
func (c *Checker) need(x ast.Expr, env *Env) int {
	switch x := x.(type) {
	case *ast.ParenExpr:
		return c.need(x.X, env)
	case *ast.Ident:
		b, ok := env.Lookup(x.Name)
		switch {
		case !ok || b.Entity == EnumValue && b.Type == nil:
			return hintType
		case b.Entity == EnumValue:
			return aloneType
		}
	case *ast.ListLit:
		n := ownType
		for _, e := range x.Elems {
			n = max(n, c.need(e, env))
		}
		return n
	case *ast.MapLit:
		n := ownType
		for _, e := range x.Entries {
			n = max(n, c.need(e.Key, env), c.need(e.Value, env))
		}
		return n
	}
	return ownType
}

// hintFor returns t as the hint for x when x takes its type from
// context, and nil otherwise, so an expression that has a type of its own
// is typed and reported the same with or without a context.
func (c *Checker) hintFor(x ast.Expr, env *Env, t types.Type) types.Type { //nolint:returninterface // a type is any of five kinds
	if t == nil || t == types.Invalid || untyped(t) || !c.needsHint(x, env) {
		return nil
	}
	return t
}

// resolveEarlier gives the untyped literals among xs the type t, now that
// an element has settled it, reporting the first that can't take it.
// Elements not typed yet are left alone.
func (c *Checker) resolveEarlier(xs []ast.Expr, t types.Type, help string) bool {
	for _, prev := range xs {
		if _, ok := c.resolve(prev, t); !ok && untyped(c.info.Types[prev]) {
			c.errorf(prev, help, "expected %s, found %s", t, describe(c.info.Types[prev]))
			return false
		}
	}
	return true
}

// unifyElem checks that element e of type t fits the list's element type
// elem, resolving an empty literal against it.
func (c *Checker) unifyElem(e ast.Expr, t, elem types.Type) (types.Type, bool) {
	if untyped(t) {
		if resolved, ok := c.resolve(e, elem); ok {
			return resolved, true
		}
	} else if types.Identical(t, elem) {
		return t, true
	}
	c.errorf(e, "every element of a list has the same type", "expected %s, found %s", elem, describe(t))
	return types.Invalid, false
}

// mapLit types a map literal: one key type, which must be usable as a
// key, and one value type. With a hint, keys and values are checked
// against it, as for lists.
func (c *Checker) mapLit(x *ast.MapLit, env *Env, hint types.Type) types.Type {
	if m, ok := elemOf(hint).(*types.Map); ok && m.Key != nil && m.Value != nil {
		for _, e := range x.Entries {
			if c.bareKey(e.Key, env, m.Key) || c.ExprAs(e.Key, env, m.Key) == types.Invalid || c.ExprAs(e.Value, env, m.Value) == types.Invalid {
				return types.Invalid
			}
		}
		return &types.Map{Key: m.Key, Value: m.Value}
	}
	var key, val types.Type
	// A hint with only a key type, from the key `has` tests, types the keys.
	var hintKey types.Type
	if m, ok := elemOf(hint).(*types.Map); ok {
		hintKey = m.Key
	}
	for i, e := range x.Entries {
		keyHint := key
		if keyHint == nil {
			keyHint = hintKey
		}
		if c.bareKey(e.Key, env, keyHint) {
			return types.Invalid
		}
		kt := c.expr(e.Key, env, c.hintFor(e.Key, env, keyHint))
		if kt == types.Invalid {
			return types.Invalid
		}
		switch {
		case key == nil:
			if !types.IsKey(kt) {
				c.errorf(e.Key, keyHelp, "%s can't be a map key", describe(kt))
				return types.Invalid
			}
			key = kt
		case !types.Identical(kt, key):
			c.errorf(e.Key, "every key of a map has the same type", "expected %s, found %s", key, describe(kt))
			return types.Invalid
		}

		var sibling types.Type
		if !untyped(val) {
			sibling = val
		}
		vt := c.expr(e.Value, env, c.hintFor(e.Value, env, sibling))
		switch {
		case vt == types.Invalid:
			return types.Invalid
		case c.looseCandidate(e.Value, vt, "a map value"):
			return types.Invalid
		case vt == types.Decision:
			// A missing key reads as the value type's zero value, and a
			// decision has none.
			c.errorf(e.Value, "a missing key would read as the zero value, and a decision has none; test decisions with `in outcome`, or collect them in a list like `[deny, approve]`",
				"a decision can't be a map value")
			return types.Invalid
		case isEnum(vt):
			c.errorf(e.Value, enumValueHelp, "an enum can't be a map value")
			return types.Invalid
		case val == nil || untyped(val) && !untyped(vt):
			earlier := make([]ast.Expr, i)
			for j := range i {
				earlier[j] = x.Entries[j].Value
			}
			if !c.resolveEarlier(earlier, vt, "every value of a map has the same type") {
				return types.Invalid
			}
			val = vt
		default:
			if !c.fitsValue(e.Value, vt, val) {
				return types.Invalid
			}
		}
	}
	return &types.Map{Key: key, Value: val}
}

// bareKey reports a map key that is a bare name nothing declares, and
// reports whether it did. A key is an expression, so `{team: "payments"}`
// reads `team` as a name; written that way it's almost always the string
// key of a YAML or JSON habit, so the help suggests the quoted string, the
// mirror of the quoted reason a constructor rejects. key is the map's key
// type so far, nil when no key has set it; when it isn't string, quoting
// wouldn't compile either, and the key is left to the plain name error.
func (c *Checker) bareKey(k ast.Expr, env *Env, key types.Type) bool {
	id, ok := k.(*ast.Ident)
	if !ok || key != nil && !types.Identical(key, types.String) {
		return false
	}
	if _, found := env.Lookup(id.Name); found {
		return false
	}
	// Next to a declared name that's close, both fixes compile and mean
	// different things, so the help offers both and the author picks. The
	// string comes first because a key that reads a name is rare.
	help := fmt.Sprintf("a map key is an expression, so `%s` reads as a name; for the string key, write `%q`", id.Name, id.Name)
	if closest, found := env.Closest(id.Name); found {
		help = fmt.Sprintf("%s, or did you mean `%s`?", help, closest)
	}
	c.errorf(id, help, "unknown name `%s`", id.Name)
	c.record(id, types.Invalid)
	return true
}

// fitsValue checks that a map value of type t matches the map's value
// type val, resolving an empty literal against it.
func (c *Checker) fitsValue(e ast.Expr, t, val types.Type) bool {
	if untyped(t) {
		if _, ok := c.resolve(e, val); ok {
			return true
		}
	} else if types.Identical(t, val) {
		return true
	}
	c.errorf(e, "every value of a map has the same type", "expected %s, found %s", val, describe(t))
	return false
}

func (c *Checker) unary(x *ast.UnaryExpr, env *Env) types.Type {
	switch x.Op {
	case ast.OpNot:
		if c.ExprAs(x.X, env, types.Bool) == types.Invalid {
			return types.Invalid
		}
		return types.Bool
	case ast.OpPresent:
		// `present` tests an optional without unwrapping it, so like `??`
		// and `?.` it only applies to a value that can be absent.
		t := c.Expr(x.X, env)
		if t == types.Invalid {
			return types.Invalid
		}
		if !isOptional(t) {
			c.errorf(x.X, "only an optional value can be absent", "`%s` is %s, which is always present", ast.Sprint(x.X), t)
			return types.Invalid
		}
		return types.Bool
	}
	t := c.Expr(x.X, env)
	switch t {
	case types.Invalid:
		return types.Invalid
	case types.Int, types.Float, types.Duration:
		return t
	}
	c.errorf(x, c.unwrapHint(x.X, t), "`-` needs int, float or duration, found %s", t)
	return types.Invalid
}

// unwrapHint is the hint for an optional used where its element type is
// needed, and empty for anything else.
func (c *Checker) unwrapHint(x ast.Expr, t types.Type) string {
	if isOptional(t) {
		return fmt.Sprintf("unwrap it with `??`, like `%s ?? <default>`", ast.Sprint(x))
	}
	return ""
}

func (c *Checker) binary(x *ast.BinaryExpr, env *Env) types.Type {
	switch x.Op {
	case ast.OpAnd, ast.OpOr, ast.OpXor:
		l := c.ExprAs(x.X, env, types.Bool)
		r := c.ExprAs(x.Y, env, types.Bool)
		if l == types.Invalid || r == types.Invalid {
			return types.Invalid
		}
		return types.Bool
	case ast.OpEq, ast.OpNotEq:
		return c.comparison(x, env, types.IsEquatable, "lists, maps and structs can't be compared yet")
	case ast.OpLt, ast.OpLtEq, ast.OpGt, ast.OpGtEq:
		return c.comparison(x, env, types.IsOrdered, "only int, float, duration and timestamp are ordered")
	case ast.OpIn, ast.OpNotIn:
		return c.membership(x, env)
	case ast.OpAllIn, ast.OpAnyIn, ast.OpOneIn, ast.OpExclusiveIn:
		return c.listOp(x, env)
	case ast.OpHas:
		return c.has(x, env)
	case ast.OpLike, ast.OpMatches:
		return c.pattern(x, env)
	case ast.OpCoalesce:
		return c.coalesce(x, env)
	case ast.OpAdd, ast.OpSub:
		return c.arith(x, env)
	}
	c.errorf(x, "", "unexpected operator %s", x.Op)
	return types.Invalid
}

// comparison checks `==`, `!=`, `<` and the rest: both sides of one type
// that supports the operator. An empty literal takes its type from the
// other side first, so `actor.regions != []` is reported as the list
// comparison it is, not as a literal without a type.
func (c *Checker) comparison(x *ast.BinaryExpr, env *Env, allowed func(types.Type) bool, why string) types.Type {
	l, r := c.operands(x, env, same, same)
	if l == types.Invalid || r == types.Invalid {
		return types.Invalid
	}
	l, r = c.unify(x.X, l, x.Y, r)
	sides := [2]struct {
		x ast.Expr
		t types.Type
	}{{x.X, l}, {x.Y, r}}
	// A type without the operator is the error even when it's optional,
	// since unwrapping it wouldn't help.
	for _, side := range sides {
		if !allowed(elemOf(side.t)) {
			help := why
			if types.IsCandidates(side.t) {
				help = candidateEquality
			}
			if hint := c.emptinessHint(x, l, r, env); hint != "" {
				help = hint
			}
			if isEnum(elemOf(side.t)) {
				help = "an enum's values have no order; test them with `==` or `in`"
			}
			c.errorf(x, help, "`%s` isn't defined for %s", x.Op, describe(side.t))
			return types.Invalid
		}
	}
	for _, side := range sides {
		if isOptional(side.t) {
			c.errorf(side.x, c.unwrapHint(side.x, side.t), "`%s` can't compare %s; unwrap it first", x.Op, side.t)
			return types.Invalid
		}
	}
	if !types.Identical(l, r) {
		help := sameTypeHint(l, r)
		if h := enumHint(x.Y, l, r); h != "" {
			help = h
		} else if h := enumHint(x.X, r, l); h != "" {
			help = h
		}
		c.errorf(x, help, "`%s` needs operands of the same type, found %s and %s", x.Op, l, r)
		return types.Invalid
	}
	return types.Bool
}

// operands types the two sides of a binary operator. The side that depends
// more on its context, such as a bare enum value, is typed after the
// other one, and hintX or hintY turns the other side's type into its
// hint, so `standard == service.tier` reads the tier first.
func (c *Checker) operands(x *ast.BinaryExpr, env *Env, hintX, hintY func(types.Type) types.Type) (types.Type, types.Type) {
	if c.need(x.X, env) > c.need(x.Y, env) {
		r := c.expr(x.Y, env, nil)
		return c.expr(x.X, env, c.lazyHint(x.X, env, hintX, r)), r
	}
	l := c.expr(x.X, env, nil)
	return l, c.expr(x.Y, env, c.lazyHint(x.Y, env, hintY, l))
}

// lazyHint is [Checker.hintFor] the hint hint derives from t, derived only
// for an operand that needs one, since deriving it can allocate.
func (c *Checker) lazyHint(x ast.Expr, env *Env, hint func(types.Type) types.Type, t types.Type) types.Type { //nolint:returninterface // a type is any of five kinds
	if !c.needsHint(x, env) {
		return nil
	}
	return c.hintFor(x, env, hint(t))
}

// same is the hint for an operand of the other operand's type.
func same(t types.Type) types.Type { return t } //nolint:returninterface // a type is any of five kinds

// elemHint is the hint for the element on the left of `in`: the element
// type of the list on the right.
func elemHint(t types.Type) types.Type { //nolint:returninterface // a type is any of five kinds
	if l, ok := t.(*types.List); ok {
		return l.Elem
	}
	return nil
}

// listHint is the hint for the list on the right of `in`: a list of the
// element on the left.
func listHint(t types.Type) types.Type { //nolint:returninterface // a type is any of five kinds
	if t == nil || t == types.Invalid || untyped(t) {
		return nil
	}
	return &types.List{Elem: t}
}

// enumHint is the hint for x of type got where an enum want is expected,
// or an optional one. A string literal gets the bare value to write, or
// what the enum declares. A value qualified with another enum, like
// `Plan.standard` for a Tier, gets want's value of that name when it has
// one. It's empty for anything else.
func enumHint(x ast.Expr, want, got types.Type) string {
	e, ok := elemOf(want).(*types.Enum)
	if !ok {
		return ""
	}
	if q, isSel := x.(*ast.SelectorExpr); isSel && isEnum(got) && e.Has(q.Sel.Name) {
		if _, isIdent := q.X.(*ast.Ident); isIdent {
			return fmt.Sprintf("%s declares %s too; write `%s.%s`, or `%s`", e.Name, q.Sel.Name, e.Name, q.Sel.Name, q.Sel.Name)
		}
	}
	lit, isLit := patternLit(x)
	if !isLit || got != types.String {
		return ""
	}
	if e.Has(lit.Value) {
		return fmt.Sprintf("an enum value is a bare name; write `%s`", lit.Value)
	}
	return "an enum value is a bare name; " + constant.EnumHelp(e, lit.Value)
}

// emptinessHint is the hint for `==` or `!=` between a list or map and an
// empty literal, on either side: what tests for emptiness instead. It's
// empty for any other comparison. l and r are the operands' types.
func (c *Checker) emptinessHint(cmp *ast.BinaryExpr, l, r types.Type, env *Env) string {
	op, x, t, other := cmp.Op, cmp.X, l, cmp.Y
	if isEmptyLit(x) {
		x, t, other = other, r, x
	}
	if op != ast.OpEq && op != ast.OpNotEq || !isEmptyLit(other) || untyped(t) {
		return ""
	}
	switch elemOf(t).(type) {
	case *types.List:
		rng := ast.Sprint(x)
		if isOptional(t) {
			rng = fmt.Sprintf("(%s ?? [])", rng)
		}
		test := fmt.Sprintf("any %s in %s: true", freeName(env), rng)
		if op == ast.OpEq {
			return fmt.Sprintf("lists have no `==`; to test that `%s` is empty, write `not (%s)`, or call a host function such as `len` if the kind declares one", ast.Sprint(x), test)
		}
		return fmt.Sprintf("lists have no `!=`; to test that `%s` isn't empty, write `%s`, or call a host function such as `len` if the kind declares one", ast.Sprint(x), test)
	case *types.Map:
		return fmt.Sprintf("maps have no `%s`; test for a key with `has`, or for emptiness with a host function such as `len` if the kind declares one", op)
	}
	return ""
}

// sameTypeHint is the hint for two operands of different types.
func sameTypeHint(l, r types.Type) string {
	switch {
	case l == types.Duration && r == types.Int || l == types.Int && r == types.Duration:
		return "a bare number is never a duration; write a literal like `30m`"
	case isNumber(l) && isNumber(r):
		return "int and float don't convert implicitly"
	}
	return ""
}

// membership checks `x in y` and `x not in y`: an element in a list, a
// key in a map, or a substring in a string.
func (c *Checker) membership(x *ast.BinaryExpr, env *Env) types.Type {
	l, r := c.operands(x, env, elemHint, listHint)
	if l == types.Invalid || r == types.Invalid {
		return types.Invalid
	}
	switch rt := r.(type) {
	case *types.List:
		elem := rt.Elem
		switch {
		case untyped(l) && !untyped(elem):
			if resolved, ok := c.resolve(x.X, elem); ok {
				l = resolved
			}
		case untyped(r) && !untyped(l):
			if resolved, ok := c.resolve(x.Y, &types.List{Elem: l}); ok {
				elem = resolved.(*types.List).Elem
			}
		}
		if untyped(l) || untyped(elem) {
			c.errorf(x, "add an element, or use it where a typed list is expected", "cannot infer the type of `%s`", ast.Sprint(x))
			return types.Invalid
		}
		if !types.Identical(l, elem) {
			c.errorf(x, elemMismatchHint(x, l, elem), "`%s` needs an element of the list's type, found %s in list<%s>", x.Op, l, elem)
			return types.Invalid
		}
		if !c.comparable(x, elem) {
			return types.Invalid
		}
	case *types.Map:
		// A map key is tested with `has` only, so there's one way to write it.
		help := fmt.Sprintf("write `%s has %s`", ast.Sprint(x.Y), ast.Sprint(x.X))
		if x.Op == ast.OpNotIn {
			help = fmt.Sprintf("write `not %s has %s`", ast.Sprint(x.Y), ast.Sprint(x.X))
		}
		c.errorf(x, help, "`%s` doesn't apply to a map; a key is tested with `has`", x.Op)
		return types.Invalid
	default:
		if r == types.String {
			if l != types.String {
				c.errorf(x, "`in` on a string tests for a substring", "`%s` needs a string on the left of a string, found %s", x.Op, describe(l))
				return types.Invalid
			}
			return types.Bool
		}
		c.errorf(x.Y, c.unwrapHint(x.Y, r), "`%s` needs a list, map or string on the right, found %s", x.Op, describe(r))
		return types.Invalid
	}
	return types.Bool
}

// elemMismatchHint is the hint for `x in xs` where x isn't of the list's
// element type elem. An enum tested against a literal list of strings
// gets the list of bare values to write instead.
func elemMismatchHint(x *ast.BinaryExpr, l, elem types.Type) string {
	if h := enumHint(x.X, elem, l); h != "" {
		return h
	}
	lit, ok := listLit(x.Y)
	e, isEnum := l.(*types.Enum)
	if !ok || !isEnum || elem != types.String {
		return sameTypeHint(l, elem)
	}
	names := make([]string, len(lit.Elems))
	for i, el := range lit.Elems {
		s, isStr := el.(*ast.StringLit)
		if !isStr {
			return sameTypeHint(l, elem)
		}
		if !e.Has(s.Value) {
			return "an enum value is a bare name; " + constant.EnumHelp(e, s.Value)
		}
		names[i] = s.Value
	}
	return fmt.Sprintf("an enum value is a bare name; write `[%s]`", strings.Join(names, ", "))
}

// listLit returns the list literal x is, looking through parentheses.
func listLit(x ast.Expr) (*ast.ListLit, bool) {
	for {
		switch v := x.(type) {
		case *ast.ParenExpr:
			x = v.X
		case *ast.ListLit:
			return v, true
		default:
			return nil, false
		}
	}
}

// listOp checks `all in`, `any in`, `one in` and `exclusive in`: two
// lists of one element type.
func (c *Checker) listOp(x *ast.BinaryExpr, env *Env) types.Type {
	l, r := c.operands(x, env, same, same)
	if l == types.Invalid || r == types.Invalid {
		return types.Invalid
	}
	l, r = c.unify(x.X, l, x.Y, r)
	for _, side := range []struct {
		x ast.Expr
		t types.Type
	}{{x.X, l}, {x.Y, r}} {
		if _, ok := side.t.(*types.List); !ok {
			c.errorf(side.x, c.unwrapHint(side.x, side.t), "`%s` needs lists on both sides, found %s", x.Op, describe(side.t))
			return types.Invalid
		}
	}
	if untyped(l) || untyped(r) {
		c.errorf(x, "add an element, or use it where a typed list is expected", "cannot infer the type of `%s`", ast.Sprint(x))
		return types.Invalid
	}
	if !types.Identical(l, r) {
		c.errorf(x, "", "`%s` needs lists of one element type, found %s and %s", x.Op, l, r)
		return types.Invalid
	}
	if !c.comparable(x, l.(*types.List).Elem) {
		return types.Invalid
	}
	return types.Bool
}

// comparable reports whether elements of type elem can be compared by x,
// and reports it at x when they can't.
func (c *Checker) comparable(x *ast.BinaryExpr, elem types.Type) bool {
	if types.IsComparable(elem) {
		return true
	}
	help := "structs have no equality; compare a field that identifies them, such as a name"
	if types.IsCandidates(elem) {
		help = candidateEquality
	}
	c.errorf(x, help,
		"`%s` can't compare elements of type %s", x.Op, elem)
	return false
}

// has checks `m has {...}` and `m has k`. A map literal on the left that
// needs its key type from context, like `{standard: 1} has t`, takes it
// from the right, which is typed first.
func (c *Checker) has(x *ast.BinaryExpr, env *Env) types.Type {
	var l, r types.Type
	if c.need(x.X, env) > c.need(x.Y, env) && !isMapLit(x.Y) {
		if r = c.Expr(x.Y, env); r == types.Invalid {
			return types.Invalid
		}
		// Only the key type is known when the right is a key, so the hint
		// is a map without a value type, which hintFor wouldn't pass on.
		hint := r
		if _, isMap := r.(*types.Map); !isMap {
			hint = &types.Map{Key: r}
		}
		l = c.exprWith(x.X, env, hint)
	} else {
		l = c.Expr(x.X, env)
	}
	if l == types.Invalid {
		return types.Invalid
	}
	m, ok := l.(*types.Map)
	if !ok {
		c.errorf(x.X, c.unwrapHint(x.X, l), "`has` needs a map on the left, found %s", l)
		return types.Invalid
	}
	// A map literal on the right is checked against the map's type, so a
	// wrong value is reported at the value; anything else must be the map's
	// type or its key type.
	if isMapLit(x.Y) {
		if c.ExprAs(x.Y, env, m) == types.Invalid || !c.comparable(x, m.Value) {
			return types.Invalid
		}
		return types.Bool
	}
	if r == nil {
		r = c.exprWith(x.Y, env, c.hintFor(x.Y, env, m.Key))
	}
	switch {
	case r == types.Invalid:
		return types.Invalid
	case types.Identical(r, m.Key):
	case !types.Identical(r, m):
		c.errorf(x.Y, "", "`has` needs %s or a key of type %s, found %s", m, m.Key, r)
		return types.Invalid
	case !c.comparable(x, m.Value):
		return types.Invalid
	}
	return types.Bool
}

// pattern checks `like` and `matches`: a string on the left and a string
// literal pattern on the right, compiled here for `matches`.
func (c *Checker) pattern(x *ast.BinaryExpr, env *Env) types.Type {
	l := c.ExprAs(x.X, env, types.String)
	lit, ok := patternLit(x.Y)
	if !ok {
		c.record(x.Y, types.String)
		c.errorf(x.Y, "patterns compile once, when the policy loads, so they can't be computed",
			"the pattern after `%s` must be a string literal", x.Op)
		return types.Invalid
	}
	c.record(lit, types.String)
	if x.Op == ast.OpMatches {
		if _, err := regexp.Compile(lit.Value); err != nil {
			c.errorf(lit, "patterns are RE2 regular expressions, as Go's regexp package reads them", "invalid regular expression: %v", err)
			return types.Invalid
		}
	}
	if l == types.Invalid {
		return types.Invalid
	}
	return types.Bool
}

// isMapLit reports whether x is a map literal, looking through parentheses.
func isMapLit(x ast.Expr) bool {
	for {
		switch v := x.(type) {
		case *ast.ParenExpr:
			x = v.X
		case *ast.MapLit:
			return true
		default:
			return false
		}
	}
}

// isEmptyLit reports whether x is `[]` or `{}`, looking through
// parentheses.
func isEmptyLit(x ast.Expr) bool {
	for {
		switch v := x.(type) {
		case *ast.ParenExpr:
			x = v.X
		case *ast.ListLit:
			return len(v.Elems) == 0
		case *ast.MapLit:
			return len(v.Entries) == 0
		default:
			return false
		}
	}
}

// freeName returns a name env doesn't bind, for a quantifier variable in a
// suggestion, so the suggestion compiles as written.
func freeName(env *Env) string {
	name := "x"
	for i := 2; ; i++ {
		if _, ok := env.Lookup(name); !ok {
			return name
		}
		name = fmt.Sprintf("x%d", i)
	}
}

// patternLit returns the string literal x is, looking through parentheses.
func patternLit(x ast.Expr) (*ast.StringLit, bool) {
	for {
		switch v := x.(type) {
		case *ast.ParenExpr:
			x = v.X
		case *ast.StringLit:
			return v, true
		default:
			return nil, false
		}
	}
}

// coalesce checks `a ?? b`: an optional on the left, its element type on
// the right, and the element type as the result.
func (c *Checker) coalesce(x *ast.BinaryExpr, env *Env) types.Type {
	l := c.Expr(x.X, env)
	if l == types.Invalid {
		return types.Invalid
	}
	opt, ok := l.(*types.Optional)
	if !ok {
		c.errorf(x.X, "only an optional (`?T`) value needs a default; this one is always present", "`??` needs an optional on the left, found %s", l)
		return types.Invalid
	}
	if c.ExprAs(x.Y, env, opt.Elem) == types.Invalid {
		return types.Invalid
	}
	return opt.Elem
}

// arith checks `+` and `-` against the table on the expressions page.
func (c *Checker) arith(x *ast.BinaryExpr, env *Env) types.Type {
	l := c.Expr(x.X, env)
	r := c.Expr(x.Y, env)
	if l == types.Invalid || r == types.Invalid {
		return types.Invalid
	}
	switch {
	case l == types.Int && r == types.Int, l == types.Float && r == types.Float, l == types.Duration && r == types.Duration:
		return l
	case l == types.Timestamp && r == types.Duration:
		return types.Timestamp
	case l == types.Timestamp && r == types.Timestamp && x.Op == ast.OpSub:
		return types.Duration
	}
	help := sameTypeHint(l, r)
	if help == "" {
		switch {
		case isOptional(l):
			help = c.unwrapHint(x.X, l)
		case isOptional(r):
			help = c.unwrapHint(x.Y, r)
		case l == types.String || r == types.String:
			help = "there is no string concatenation"
		default:
			help = "`+` and `-` work on int, float and duration, and on a timestamp with a duration"
		}
	}
	c.errorf(x, help, "`%s` isn't defined for %s and %s", x.Op, l, r)
	return types.Invalid
}

// selector checks `x.name` or `x?.name`, the end of a chain; see chain.
func (c *Checker) selector(x *ast.SelectorExpr, env *Env) types.Type {
	return c.chain(x, env)
}

// chain types the end of an optional chain: a run of `.name`, `?.name`
// and `[index]` that no parentheses break. A `?.` whose operand is absent
// makes the whole run absent, as in TypeScript, so the chain's type is
// its last link's type made optional as soon as the run holds a `?.`.
// `release?.meta.owner` is then `?string` even though `meta` isn't
// optional. An optional link still needs its own `?.`: if `meta` were
// `?Meta`, reading `.owner` from it would be an error.
func (c *Checker) chain(x ast.Expr, env *Env) types.Type {
	t, short := c.link(x, env)
	if !short || t == types.Invalid {
		return t
	}
	if isOptional(t) {
		return t
	}
	return &types.Optional{Elem: t}
}

// link types one link of a chain as if no `?.` before it found its
// operand absent, and reports whether one can.
func (c *Checker) link(x ast.Expr, env *Env) (types.Type, bool) {
	switch x := x.(type) {
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			b, found := env.Lookup(id.Name)
			if found && (b.Entity == Module || b.Entity == Invocable) {
				return c.qualified(x, b), false
			}
			if found && b.Entity == EnumType {
				return c.qualifiedEnum(x, b.Type.(*types.Enum)), false
			}
		}
		base, short := c.linkBase(x.X, env)
		t, opt := c.field(x, base, env)
		return t, short || opt
	case *ast.IndexExpr:
		base, short := c.linkBase(x.X, env)
		return c.indexOf(x, base, env), short
	}
	return c.Expr(x, env), false
}

// linkBase types the operand of a link. The previous link of the same
// chain is recorded with its link type, which is what the evaluator
// compiles it by; anything else is an ordinary expression.
func (c *Checker) linkBase(x ast.Expr, env *Env) (types.Type, bool) {
	switch x.(type) {
	case *ast.SelectorExpr, *ast.IndexExpr:
		t, short := c.link(x, env)
		return c.record(x, t), short
	}
	return c.Expr(x, env), false
}

// field types the field x selects from base, and reports whether x is a
// `?.`, which reads the field from the struct inside an optional base.
func (c *Checker) field(x *ast.SelectorExpr, base types.Type, env *Env) (types.Type, bool) {
	if base == types.Invalid {
		return types.Invalid, false
	}
	operand := ast.Sprint(x.X)
	if base == types.Decision {
		return c.outcomeRef(x, env), false
	}
	if x.Optional {
		opt, ok := base.(*types.Optional)
		if !ok {
			c.errorf(x.Sel, fmt.Sprintf("read the field with `%s.%s`; `?.` is for a struct that may be absent", operand, x.Sel.Name),
				"`%s` isn't optional", operand)
			return types.Invalid, false
		}
		base = opt.Elem
	}
	switch t := base.(type) {
	case *types.Struct:
		decl := env.Kind().Type(t.Name)
		if decl == nil {
			decl = t
		}
		if f := decl.Field(x.Sel.Name); f != nil {
			return f.Type, x.Optional
		}
		help := fmt.Sprintf("%s declares: %s", decl.Name, decl.FieldNames())
		if closest, ok := c.closestField(decl, x.Sel.Name); ok {
			help = fmt.Sprintf("did you mean %q? %s", closest, help)
		}
		c.errorf(x.Sel, help, "unknown field %q on type %s", x.Sel.Name, decl.Name)
		return types.Invalid, false
	case *types.List:
		if _, ok := x.X.(*ast.Outcome); ok {
			return c.candidates(x, env), false
		}
		if cand, ok := t.Elem.(*types.Candidate); ok {
			return c.narrow(x, t, cand, env), false
		}
	case *types.Candidate:
		return c.candidateField(x, t), false
	case *types.Optional:
		if _, ok := t.Elem.(*types.Struct); ok {
			c.errorf(x.Sel, fmt.Sprintf("read the field with `%s?.%s`", operand, x.Sel.Name),
				"`%s` is %s, which may be absent", operand, t)
			return types.Invalid, false
		}
	}
	if x.Optional {
		c.errorf(x.Sel, "", "`%s` holds %s, which has no fields", operand, base)
		return types.Invalid, false
	}
	c.errorf(x.Sel, c.unwrapHint(x.X, base), "`%s` is %s, which has no fields", operand, base)
	return types.Invalid, false
}

// outcomeRef types `decision.reason`, a decision value naming one reason.
// The operand has to be the decision's bare name, and the reason one the
// decision declares, or on an open decision any plain identifier.
func (c *Checker) outcomeRef(x *ast.SelectorExpr, env *Env) types.Type {
	id, ok := x.X.(*ast.Ident)
	if !ok || x.Optional {
		c.errorf(x.Sel, "a reason follows a decision's name directly, like `approve.release_manager`", "`%s` names no reason", ast.Sprint(x))
		return types.Invalid
	}
	d := env.Kind().Decision(id.Name)
	if d == nil {
		// A variable holding a decision value, `any d in outcome: d.x`: the
		// value already has its reason, and there's no decision to name.
		c.errorf(x.Sel, fmt.Sprintf("compare the whole value instead, like `%s == <decision>.%s`, or test it with `in`", id.Name, x.Sel.Name),
			"`%s` is a decision value, not a decision's name, so `.%s` names no reason", id.Name, x.Sel.Name)
		return types.Invalid
	}
	if d.TakesReason(x.Sel.Name) {
		return types.Decision
	}
	help := d.Declares()
	if closest, found := nearest(x.Sel.Name, d.Reasons); found {
		help = fmt.Sprintf("did you mean `%s`? %s", closest, help)
	}
	c.errorf(x.Sel, help, "decision %s has no reason `%s`", d.Name, x.Sel.Name)
	return types.Invalid
}

// candidates types `outcome.<decision>`: the candidates of one decision
// that the host gets back, each with the decision's payload fields and
// its reason.
func (c *Checker) candidates(x *ast.SelectorExpr, env *Env) types.Type {
	k := env.Kind()
	d := k.Decision(x.Sel.Name)
	if d == nil {
		names := make([]string, len(k.Decisions))
		for i, d := range k.Decisions {
			names[i] = d.Name
		}
		help := "`outcome.<decision>` reads the candidates of one decision; the kind declares: " + strings.Join(names, ", ")
		if closest, found := nearest(x.Sel.Name, names); found {
			help = fmt.Sprintf("did you mean `%s`? %s", closest, help)
		}
		c.errorf(x.Sel, help, "the kind declares no decision `%s`", x.Sel.Name)
		return types.Invalid
	}
	return &types.List{Elem: candidateType(d)}
}

// candidateType is the type of one candidate of d: its payload fields
// and its reason.
func candidateType(d *kind.Decision) *types.Candidate {
	fields := make([]*types.Field, len(d.Fields))
	for i, f := range d.Fields {
		fields[i] = &types.Field{Name: f.Name, Type: f.Type}
	}
	return types.NewCandidate(d.Name, fields)
}

// narrow types `<candidates>.<reason>`, the candidates of l with one of
// their decision's reasons. A payload field in that place is a field of
// each candidate, which the error says how to read; that holds on an open
// decision too, where any other name is a reason.
func (c *Checker) narrow(x *ast.SelectorExpr, l *types.List, cand *types.Candidate, env *Env) types.Type {
	d := env.Kind().Decision(cand.Decision)
	if d.HasReason(x.Sel.Name) || cand.Field(x.Sel.Name) == nil && d.TakesReason(x.Sel.Name) {
		return l
	}
	help := d.Declares()
	if cand.Field(x.Sel.Name) != nil {
		v := freeName(env)
		help = fmt.Sprintf("`%s` is a field of each candidate, not of the list; read it per candidate, like `all %s in %s: %s.%s ...`",
			x.Sel.Name, v, ast.Sprint(x.X), v, x.Sel.Name)
	} else if closest, found := nearest(x.Sel.Name, d.Reasons); found {
		help = fmt.Sprintf("did you mean `%s`? %s", closest, help)
	}
	c.errorf(x.Sel, help, "decision %s has no reason `%s`", d.Name, x.Sel.Name)
	return types.Invalid
}

// candidateField types a field of one candidate: a payload field of its
// decision, or `reason`.
func (c *Checker) candidateField(x *ast.SelectorExpr, cand *types.Candidate) types.Type {
	if f := cand.Field(x.Sel.Name); f != nil {
		return f.Type
	}
	names := make([]string, len(cand.Fields))
	for i, f := range cand.Fields {
		names[i] = f.Name
	}
	help := fmt.Sprintf("%s has: %s", aOrAn(cand.String()), cand.FieldNames())
	if closest, found := nearest(x.Sel.Name, names); found {
		help = fmt.Sprintf("did you mean %q? %s", closest, help)
	}
	c.errorf(x.Sel, help, "unknown field %q on %s", x.Sel.Name, aOrAn(cand.String()))
	return types.Invalid
}

// looseCandidate reports a candidate, or a list of them, collected into
// a literal as what, where the order and equality candidates don't have
// could leak.
func (c *Checker) looseCandidate(e ast.Expr, t types.Type, what string) bool {
	if !types.IsCandidates(t) {
		return false
	}
	c.errorf(e, candidateHelp, "%s can't be %s", describe(t), what)
	return true
}

func (c *Checker) closestField(s *types.Struct, name string) (string, bool) {
	names := make([]string, len(s.Fields))
	for i, f := range s.Fields {
		names[i] = f.Name
	}
	return nearest(name, names)
}

// index checks `x[i]`, the end of a chain; see chain.
func (c *Checker) index(x *ast.IndexExpr, env *Env) types.Type {
	return c.chain(x, env)
}

// indexOf types `x[i]` on base: a map by its key type, or a list by an
// int.
func (c *Checker) indexOf(x *ast.IndexExpr, base types.Type, env *Env) types.Type {
	switch t := base.(type) {
	case *types.Map:
		if c.ExprAs(x.Index, env, t.Key) == types.Invalid {
			return types.Invalid
		}
		return t.Value
	case *types.List:
		if _, ok := t.Elem.(*types.Candidate); ok {
			c.errorf(x, fmt.Sprintf("the order of candidates isn't part of the outcome; test every one with `all %s in %s: ...`, or `any`", freeName(env), ast.Sprint(x.X)),
				"`%s` is a list of candidates, which can't be indexed", ast.Sprint(x.X))
			return types.Invalid
		}
		if c.ExprAs(x.Index, env, types.Int) == types.Invalid {
			return types.Invalid
		}
		return t.Elem
	case types.Basic:
		if t == types.Invalid {
			return types.Invalid
		}
	}
	c.errorf(x.X, c.unwrapHint(x.X, base), "`%s` is %s, which can't be indexed", ast.Sprint(x.X), base)
	return types.Invalid
}

// call checks `f(args)`: a host function with matching arguments.
func (c *Checker) call(x *ast.CallExpr, env *Env) types.Type {
	name, ok := x.Fun.(*ast.Ident)
	if !ok {
		c.errorf(x.Fun, "policies can only call the host functions the kind declares", "`%s` isn't a function", ast.Sprint(x.Fun))
		return types.Invalid
	}
	b, found := env.Lookup(name.Name)
	switch {
	case !found:
		help := "policies can only call the host functions the kind declares"
		if c.kindless != "" {
			help = kindlessHelp
		}
		if closest, ok := env.Closest(name.Name); ok {
			help = fmt.Sprintf("did you mean `%s`?", closest)
		}
		c.errorf(name, help, "unknown function `%s`", name.Name)
		return types.Invalid
	case b.Entity != Function:
		c.errorf(name, "policies can only call the host functions the kind declares", "`%s` is %s %s, not a function", name.Name, article(b.Entity), b.Entity)
		return types.Invalid
	}
	f := b.Func
	c.record(name, f.Result)
	if len(x.Args) != len(f.Params) {
		c.errorf(x, "it's declared as: "+f.Signature(), "`%s` takes %d argument%s, found %d", f.Name, len(f.Params), plural(len(f.Params)), len(x.Args))
		return types.Invalid
	}
	valid := true
	for i, arg := range x.Args {
		if c.ExprAs(arg, env, f.Params[i]) == types.Invalid {
			valid = false
		}
	}
	if !valid {
		return types.Invalid
	}
	return f.Result
}

// structLit checks a struct value, `Step(upstream: "bedrock")`: the name
// is a struct type of the kind, every field is one the type declares,
// given once and with a value of its type, and only an optional field is
// left out, which makes it absent.
func (c *Checker) structLit(x *ast.StructLit, env *Env) types.Type {
	var s *types.Struct
	if k := env.Kind(); k != nil {
		s = k.Type(x.Type.Name)
	}
	if s == nil {
		c.unknownStruct(x, env)
		for _, f := range x.Fields {
			c.Expr(f.Value, env)
		}
		return types.Invalid
	}
	c.record(x.Type, s)
	valid := true
	given := map[string]bool{}
	for _, arg := range x.Fields {
		f := s.Field(arg.Name.Name)
		if f == nil {
			help := fmt.Sprintf("%s has: %s", s.Name, s.FieldNames())
			if closest, ok := nearest(arg.Name.Name, fieldNames(s)); ok {
				help = fmt.Sprintf("did you mean `%s`? %s", closest, help)
			}
			c.errorf(arg.Name, help, "type %s has no field `%s`", s.Name, arg.Name.Name)
			c.Expr(arg.Value, env)
			valid = false
			continue
		}
		if given[f.Name] {
			c.errorf(arg.Name, "give each field once", "field `%s` is given twice", f.Name)
			valid = false
		}
		given[f.Name] = true
		want := f.Type
		if opt, ok := want.(*types.Optional); ok {
			want = opt.Elem
		}
		if c.ExprAs(arg.Value, env, want) == types.Invalid {
			valid = false
		}
	}
	for _, f := range s.Fields {
		if _, optional := f.Type.(*types.Optional); !given[f.Name] && !optional {
			c.errorf(x, fmt.Sprintf("%s has: %s; only a field of an optional type, `?T`, can be left out", s.Name, s.FieldNames()),
				"type %s needs field `%s`", s.Name, f.Name)
			valid = false
		}
	}
	if !valid {
		return types.Invalid
	}
	return s
}

// unknownStruct reports a struct value whose name isn't a struct type of
// the kind, and says what the name is instead when it's something else.
func (c *Checker) unknownStruct(x *ast.StructLit, env *Env) {
	name := x.Type.Name
	if b, found := env.Lookup(name); found {
		switch b.Entity {
		case Function:
			c.errorf(x.Type, "it's declared as: "+b.Func.Signature(), "`%s` is a host function, and its arguments aren't named", name)
		case DecisionName:
			c.errorf(x.Type, "a constructor is a statement of a rule, like `when ... { "+name+"(reason: ...) }`", "decision `%s` can't be built as a value", name)
		default:
			c.errorf(x.Type, "only a struct type the kind declares can be built by naming its fields", "`%s` is %s %s, not a struct type", name, article(b.Entity), b.Entity)
		}
		return
	}
	var names []string
	if k := env.Kind(); k != nil {
		for _, t := range k.Types {
			names = append(names, t.Name)
		}
	}
	help := "the kind declares no struct types"
	if c.kindless != "" {
		help = kindlessStructHelp
	}
	if len(names) > 0 {
		help = "the kind declares: " + strings.Join(names, ", ")
		if closest, ok := nearest(name, names); ok {
			help = fmt.Sprintf("did you mean `%s`? %s", closest, help)
		}
	}
	c.errorf(x.Type, help, "unknown struct type `%s`", name)
}

func fieldNames(s *types.Struct) []string {
	names := make([]string, len(s.Fields))
	for i, f := range s.Fields {
		names[i] = f.Name
	}
	return names
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// quant checks `any x in xs: body` and `all x in xs: body`: a list to
// range over, a fresh variable of its element type, and a bool body.
func (c *Checker) quant(x *ast.QuantExpr, env *Env) types.Type {
	if c.binder(x.Op.String(), "quantifiers range over lists", QuantVar, x.Var, x.Range, x.Body, env, types.Bool) == nil {
		return types.Invalid
	}
	return types.Bool
}

// filter checks `filter x in xs: body` the way quant does, and has the
// type of the list it filters.
func (c *Checker) filter(x *ast.FilterExpr, env *Env) types.Type {
	if x.Each {
		return c.each(x, env)
	}
	l := c.binder("filter", "a filter ranges over a list", FilterVar, x.Var, x.Range, x.Body, env, types.Bool)
	if l == nil {
		return types.Invalid
	}
	return l
}

// each checks `collect x in xs: body`: the binder of a filter, with a
// body of any one type, which is the element type of the list it makes.
func (c *Checker) each(x *ast.FilterExpr, env *Env) types.Type {
	if c.binder("collect", "a collect ranges over a list", FilterVar, x.Var, x.Range, x.Body, env, nil) == nil {
		return types.Invalid
	}
	elem := c.info.TypeOf(x.Body)
	if elem == nil || elem == types.Invalid {
		return types.Invalid
	}
	if untyped(elem) {
		c.errorf(x.Body, "give the list an element, or build the value from one of the kind's types", "cannot infer the type of `%s`", ast.Sprint(x.Body))
		return types.Invalid
	}
	return &types.List{Elem: elem}
}

// binder checks the `x in xs: body` of a quantifier or a filter, spelled
// kw: a list to range over, a fresh variable of its element type, and a
// bool body. It returns the range's list type, or nil after reporting an
// error. what says what the form ranges over, for the error on a range
// that isn't a list.
func (c *Checker) binder(kw, what string, ent Entity, v *ast.Ident, rng, body ast.Expr, env *Env, want types.Type) *types.List {
	t := c.Expr(rng, env)
	if t == types.Invalid {
		return nil
	}
	l, ok := t.(*types.List)
	if !ok {
		help := what
		if m, isMap := t.(*types.Map); isMap {
			help = fmt.Sprintf("%s; to test a map's keys, index it or use `has` on %s", what, m)
		} else if isOptional(t) {
			help = c.unwrapHint(rng, t)
		}
		c.errorf(rng, help, "`%s` needs a list to range over, found %s", kw, t)
		return nil
	}

	inner := env.Child()
	c.scope(inner, rng.End(), body.End(), false)
	b := Binding{Entity: ent, Type: l.Elem, Decl: v}
	if prev, ok := inner.Declare(v.Name, b); !ok {
		if !c.keeps(prev) {
			c.errorf(v, "nothing shadows anything; pick a name that isn't in use",
				"`%s` is already the name of %s %s", v.Name, article(prev.Entity), prev.Entity)
			return nil
		}
		inner.Bind(v.Name, b)
		c.info.Shadows = append(c.info.Shadows, v)
	}
	c.record(v, l.Elem)
	if want == nil {
		if c.Expr(body, inner) == types.Invalid {
			return nil
		}
		return l
	}
	if c.ExprAs(body, inner, want) == types.Invalid {
		return nil
	}
	return l
}

func article(e Entity) string {
	if e == Input || e == EnumValue || e == EnumType {
		return "an"
	}
	return "a"
}

// aOrAn prefixes s with the indefinite article its first letter takes.
func aOrAn(s string) string {
	if s != "" && strings.ContainsRune("aeiou", rune(s[0])) {
		return "an " + s
	}
	return "a " + s
}
