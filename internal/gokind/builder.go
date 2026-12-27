package gokind

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/spechtlabs/sigil/internal/constant"
	"github.com/spechtlabs/sigil/internal/diag"
	"github.com/spechtlabs/sigil/internal/kind"
	"github.com/spechtlabs/sigil/internal/parser"
	"github.com/spechtlabs/sigil/internal/types"
)

const supportedTypes = "policies read bool, int, int64, float64, string, time.Duration, time.Time, slices, maps, pointers and tagged structs"

type builder struct {
	kind    *kind.Kind
	binding *Binding
	structs map[reflect.Type]*types.Struct // Go struct types already converted
	reached map[*types.Enum]bool           // enums already added to the kind
	payload map[reflect.Type]string        // payload type to the first decision that declared it
	errs    diag.ErrorList
}

// tagged is a struct field with a `policy` tag.
type tagged struct {
	name    string
	options string // everything after the name in the tag
	field   reflect.StructField
}

func (b *builder) errorf(help, format string, args ...any) {
	b.errs = append(b.errs, &diag.Error{Msg: fmt.Sprintf(format, args...), Help: help})
}

// inputs turns each tagged field of the input struct into an input.
func (b *builder) inputs(t reflect.Type) {
	if t == nil || t.Kind() != reflect.Struct {
		b.errorf("NewKind's type parameter is the input struct; its tagged fields become the inputs", "input type %v is not a struct", t)
		return
	}
	for _, f := range b.taggedFields(t, "input") {
		b.noOptions(f, "input")
		b.binding.Fields["."+f.name] = f.field.Index
		b.kind.Inputs = append(b.kind.Inputs, &kind.Input{Name: f.name, Type: b.convert(f.field.Type, f.name)})
	}
}

// taggedFields returns the fields of t that carry a `policy:"name"` tag,
// reporting tagged fields that can't be read.
func (b *builder) taggedFields(t reflect.Type, where string) []tagged {
	var out []tagged
	for f := range t.Fields() {
		tag, ok := f.Tag.Lookup("policy")
		if !ok || tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		switch {
		case name == "":
			b.errorf("write the name policies use, like `policy:\"tier\"`", "%s: field %s has an empty policy tag", where, f.Name)
			continue
		case !f.IsExported():
			b.errorf("reflection can only read exported fields; export it or drop the tag", "%s: field %s is unexported but tagged %q", where, f.Name, name)
			continue
		case f.Anonymous:
			b.errorf("give the embedded struct a field name, or tag its fields directly", "%s: embedded field %s can't be tagged", where, f.Name)
			continue
		}
		out = append(out, tagged{field: f, name: name, options: options})
	}
	return out
}

// noOptions reports tag options on a field that takes none. The only
// option is a payload field's `default=`; inputs and the fields of struct
// types have no defaults, as in a kind file.
func (b *builder) noOptions(f tagged, where string) {
	if f.options != "" {
		b.errorf("only decision payload fields take a tag option, `default=<constant>`; drop it from this tag",
			"%s: field %s has tag option %q, which only a decision payload field takes", where, f.field.Name, f.options)
	}
}

// convert maps a Go type to a Sigil type, registering struct types as it
// meets them. A registered enum type is its enum; any other named string
// type is a string. path names the field for messages.
func (b *builder) convert(t reflect.Type, path string) types.Type {
	if e, ok := b.binding.Enums[t]; ok {
		b.reach(e)
		return e
	}
	if t == durationType {
		return types.Duration
	}
	if t == timeType {
		return types.Timestamp
	}
	switch t.Kind() {
	case reflect.Bool:
		return types.Bool
	case reflect.Int, reflect.Int64:
		return types.Int
	case reflect.Float64:
		return types.Float
	case reflect.String:
		return types.String
	case reflect.Slice:
		return &types.List{Elem: b.convert(t.Elem(), path)}
	case reflect.Map:
		return &types.Map{Key: b.convert(t.Key(), path), Value: b.convert(t.Elem(), path)}
	case reflect.Pointer:
		switch t.Elem().Kind() {
		case reflect.Pointer:
			b.errorf("optionals don't nest; use a single pointer", "%s: %v is a pointer to a pointer", path, t)
			return types.Invalid
		case reflect.Slice:
			b.errorf("use the slice itself; a nil slice already reads as an empty list", "%s: %v is a pointer to a slice", path, t)
			return types.Invalid
		case reflect.Map:
			b.errorf("use the map itself; a nil map already reads as an empty map", "%s: %v is a pointer to a map", path, t)
			return types.Invalid
		}
		return &types.Optional{Elem: b.convert(t.Elem(), path)}
	case reflect.Struct:
		return b.structType(t, path)
	}
	b.errorf(supportedTypes, "%s: unsupported type %v", path, t)
	return types.Invalid
}

// structType returns the Sigil struct for a Go struct type, converting
// it on first sight. The shell is registered before its fields, so a
// recursive type resolves to itself and Validate reports the cycle.
func (b *builder) structType(t reflect.Type, path string) types.Type {
	if s, ok := b.structs[t]; ok {
		return s
	}
	name := t.Name()
	if name == "" {
		b.errorf("declare a named struct type; its name becomes the type's name in policies", "%s: anonymous struct types can't be exported", path)
		return types.Invalid
	}
	if prev, clash := b.binding.Structs[name]; clash {
		b.errorf("two Go types would export as one Sigil type; rename one", "%s: type %v and type %v both export as `%s`", path, prev, t, name)
		return types.Invalid
	}

	s := &types.Struct{Name: name}
	b.structs[t] = s
	b.binding.Structs[name] = t
	b.kind.Types = append(b.kind.Types, s)
	for _, f := range b.taggedFields(t, "type "+name) {
		b.noOptions(f, "type "+name)
		b.binding.Fields[name+"."+f.name] = f.field.Index
		s.Fields = append(s.Fields, &types.Field{Name: f.name, Type: b.convert(f.field.Type, name+"."+f.name)})
	}
	return s
}

// decision turns a payload struct into a decision's fields. A tag's
// `default=` option is parsed as a Sigil constant of the field's type.
func (b *builder) decision(d Decision) {
	dec := &kind.Decision{Name: d.Name, Reasons: d.Reasons, Open: d.Open}
	b.kind.Decisions = append(b.kind.Decisions, dec)
	if d.Payload == nil || d.Payload.Kind() != reflect.Struct {
		b.errorf("a decision's payload is a struct with tagged fields, or policy.None", "decision %s: payload type %v is not a struct", d.Name, d.Payload)
		return
	}
	b.binding.Payloads[d.Name] = d.Payload
	if prev, shared := b.payload[d.Payload]; shared && prev != d.Name {
		b.errorf(sharedPayloadHelp(d), "decisions %s and %s share payload type %v", prev, d.Name, d.Payload)
	} else {
		b.payload[d.Payload] = d.Name
	}
	for _, f := range b.taggedFields(d.Payload, "decision "+d.Name) {
		b.binding.Fields["decision "+d.Name+"."+f.name] = f.field.Index
		field := &kind.Field{Name: f.name, Type: b.convert(f.field.Type, "decision "+d.Name+"."+f.name)}
		if src, ok := strings.CutPrefix(f.options, "default="); ok {
			b.setDefault(field, d.Name, src)
		} else if f.options != "" {
			b.errorf("the only tag option is `default=<constant>`", "decision %s: field %s has unknown tag option %q", d.Name, f.name, f.options)
		}
		dec.Fields = append(dec.Fields, field)
	}
}

// setDefault parses a tag's default as a Sigil constant of the field's
// type. On failure the field keeps HasDefault with a nil value, which
// tells Validate the problem is already reported.
func (b *builder) setDefault(field *kind.Field, decision, src string) {
	if field == nil {
		return
	}
	field.HasDefault = true
	where := fmt.Sprintf("decision %s: field %s: default %q", decision, field.Name, src)
	x, errs := parser.ParseExpr("", []byte(src))
	if errs != nil {
		b.errorf("write the default as a Sigil literal, like `default=1h` or `default=[\"a\"]`", "%s: %s", where, errs[0].Msg)
		return
	}
	v, err := constant.Eval(x, field.Type)
	if err != nil {
		b.errorf(err.Help, "%s: %s", where, err.Msg)
		return
	}
	field.Default = v
}

// fn derives a host function's signature from the Go function's type.
// It takes any parameters policies can pass and returns a value, or a
// value and an error.
func (b *builder) fn(f Func) {
	v := reflect.ValueOf(f.Fn)
	if !v.IsValid() || v.Kind() != reflect.Func {
		b.errorf("pass a Go function, like `policy.WithFunc(\"split\", strings.Split)`", "function %s: %v is not a function", f.Name, f.Fn)
		return
	}
	t := v.Type()
	fn := &kind.Func{Name: f.Name}
	b.kind.Funcs = append(b.kind.Funcs, fn)
	b.binding.Funcs[f.Name] = v

	if t.IsVariadic() {
		b.errorf("policies pass a fixed number of arguments; wrap the function", "function %s: variadic functions aren't supported", f.Name)
	}
	for i := 0; i < t.NumIn(); i++ {
		fn.Params = append(fn.Params, b.convert(t.In(i), fmt.Sprintf("function %s, parameter %d", f.Name, i+1)))
	}

	switch {
	case t.NumOut() == 1 && t.Out(0) != errorType:
		fn.Result = b.convert(t.Out(0), "function "+f.Name+", result")
	case t.NumOut() == 2 && t.Out(1) == errorType:
		fn.Result = b.convert(t.Out(0), "function "+f.Name+", result")
	default:
		b.errorf("a host function returns a value, or a value and an error", "function %s: unsupported results %v", f.Name, t)
		fn.Result = types.Invalid
	}
}

// sharedPayloadHelp suggests a payload type of d's own. A type switch on
// a result's typed payload tells decisions apart by type, so two
// decisions sharing one would land in the same case. A named type over
// the shared struct keeps its fields and tags.
func sharedPayloadHelp(d Decision) string {
	name := payloadName(d.Name)
	if d.Payload.NumField() == 0 {
		return fmt.Sprintf("give each decision its own payload type, like `type %s struct{}`, so a type switch on the result tells them apart", name)
	}
	return fmt.Sprintf("give each decision its own payload type, like `type %s %s`, which keeps its fields, so a type switch on the result tells them apart", name, typeName(d.Payload))
}

// payloadName is the conventional payload type name for a decision:
// release_manager becomes ReleaseManagerData.
func payloadName(decision string) string {
	var sb strings.Builder
	for word := range strings.SplitSeq(decision, "_") {
		if word != "" {
			sb.WriteString(strings.ToUpper(word[:1]) + word[1:])
		}
	}
	return sb.String() + "Data"
}

// typeName is t as the host's own package writes it: its bare name, or
// the type literal of an unnamed type.
func typeName(t reflect.Type) string {
	if t.Name() != "" {
		return t.Name()
	}
	return t.String()
}
