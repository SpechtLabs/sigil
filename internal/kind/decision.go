package kind

import (
	"slices"
	"strings"

	"github.com/spechtlabs/sigil/internal/constant"
	"github.com/spechtlabs/sigil/internal/types"
)

// OpenReason is how a reason list spells that it's open, in a kind file
// and in the Go API: `reason: no_rule_matched | any`. It's a keyword, so
// no reason can be called that.
const OpenReason = "any"

// Decision is a decision constructor: its payload schema and the reasons
// it can be constructed with. Every constructor names one reason with
// `reason:`. Reasons are names, not strings, and they're scoped to their
// decision rather than the kind's namespace, so two decisions may declare
// the same reason.
//
// A closed decision takes only the reasons it declares. An open one,
// `reason: a | any` in a kind file, also takes any other name a policy
// writes: using a reason in a constructor is what declares it. The kind
// itself only ever names declared reasons, in its precedence, its
// exclusive sets, its default and its conflict outcome.
type Decision struct {
	Name    string
	Fields  []*Field // the payload fields, in declaration order, the reason excluded
	Reasons []string // the declared reasons; a set, so their order is only the printing order
	// Ranked holds the reasons in precedence order when the kind ranks
	// them with a scoped `precedence`; nil when it doesn't.
	Ranked []string
	// Open says the reason list ends in `any`: a policy may construct the
	// decision with a reason the kind doesn't declare.
	Open bool
}

// HasReason reports whether the decision declares the reason.
func (d *Decision) HasReason(name string) bool { return slices.Contains(d.Reasons, name) }

// TakesReason reports whether a policy may construct the decision with
// the reason: a declared one, or on an open decision any plain
// identifier.
func (d *Decision) TakesReason(name string) bool {
	return d.HasReason(name) || d.Open && isIdent(name)
}

// ReasonRank returns the reason's position in the decision's ranking,
// from 0 for the highest, or 0 when the kind doesn't rank this decision's
// reasons, so every reason ties. On a closed decision a reason the
// ranking doesn't name also gets 0. On an open one, a reason the kind
// doesn't declare ranks below every declared reason, level with the
// other undeclared ones.
func (d *Decision) ReasonRank(name string) int {
	for i, r := range d.Ranked {
		if r == name {
			return i
		}
	}
	if d.Open {
		return len(d.Ranked)
	}
	return 0
}

// ReasonList renders the reason list as a kind file writes it after
// `reason:`: `a | b`, `a | any` or `any`.
func (d *Decision) ReasonList() string {
	if !d.Open {
		return strings.Join(d.Reasons, " | ")
	}
	return strings.Join(append(slices.Clip(d.Reasons), OpenReason), " | ")
}

// Declares says which reasons the decision takes, for the help of an
// error about a reason: "deny declares: not_eligible, soak_too_short",
// and for an open decision "route declares: no_rule_matched, and takes
// any other reason" or "route takes any reason".
func (d *Decision) Declares() string {
	switch {
	case !d.Open:
		return d.Name + " declares: " + strings.Join(d.Reasons, ", ")
	case len(d.Reasons) == 0:
		return d.Name + " takes any reason"
	}
	return d.Name + " declares: " + strings.Join(d.Reasons, ", ") + ", and takes any other reason"
}

// Outcome is a decision, or one reason of it, as `exclusive` names them.
type Outcome struct {
	Decision string
	Reason   string // empty for the whole decision
}

// String implements [fmt.Stringer]. It renders the outcome as a kind file
// writes it: `approve` or `approve.release_manager`.
func (o Outcome) String() string {
	if o.Reason == "" {
		return o.Decision
	}
	return o.Decision + "." + o.Reason
}

// Matches reports whether a candidate of the decision and reason is one
// of the outcomes o names: any reason when o names the decision alone.
func (o Outcome) Matches(decision, reason string) bool {
	return o.Decision == decision && (o.Reason == "" || o.Reason == reason)
}

// Undeclared is the help for a reason the kind itself names, in a
// precedence, an exclusive set, its default or its conflict outcome,
// without declaring it on d. A closed decision lists what it declares. An
// open one takes any reason from a policy, but a kind names only the
// reasons it declares, so the help spells the list with this one added.
func (d *Decision) Undeclared(reason string) string {
	if !d.Open {
		return d.Declares()
	}
	list := d.ReasonList()
	if isIdent(reason) {
		list = strings.Join(append(slices.Clip(d.Reasons), reason, OpenReason), " | ")
	}
	return "a kind names only the reasons it declares; declare it, like `reason: " + list + "`"
}

// Field is a payload field. Default holds a constant in the evaluator's
// representation (see [constant.Conforms]) when HasDefault is set; a field
// without a default is required at every call site. A nil Default with
// HasDefault set means the kind's source couldn't produce the value and
// has reported why, so Validate doesn't report it again.
type Field struct {
	Type       types.Type
	Default    any
	Name       string
	HasDefault bool
}

// Field returns the payload field called name, or nil.
func (d *Decision) Field(name string) *Field {
	for _, f := range d.Fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// Signature describes the declaration on one line, in prose, for a help
// like "approve takes reason: release_manager | payments_sre, and bake:
// duration = 1h", or "deny takes reason: not_eligible" without a payload.
// It's a whole sentence, not kind-file syntax, so nobody copies it into a
// kind file.
func (d *Decision) Signature() string {
	fields := d.body()
	if n := len(fields); n > 1 {
		fields[n-1] = "and " + fields[n-1]
	}
	return d.Name + " takes " + strings.Join(fields, ", ")
}

// Source renders the declaration as a kind file writes it: the reason
// first, then the payload fields in declaration order, one per line,
// ending in a newline.
func (d *Decision) Source() string {
	var b strings.Builder
	b.WriteString("decision " + d.Name + " {\n")
	for _, line := range d.body() {
		b.WriteString("  " + line + "\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// body renders the declaration's fields: `reason: a | b`, then each
// payload field as `bake: duration` or `bake: duration = 1h`.
func (d *Decision) body() []string {
	lines := make([]string, 0, 1+len(d.Fields))
	lines = append(lines, "reason: "+d.ReasonList())
	for _, f := range d.Fields {
		line := f.Name + ": " + f.Type.String()
		if f.HasDefault {
			line += " = " + constant.Format(f.Default)
		}
		lines = append(lines, line)
	}
	return lines
}
