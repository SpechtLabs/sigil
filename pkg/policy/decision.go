package policy

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/spechtlabs/sigil/internal/diag"
	"github.com/spechtlabs/sigil/internal/gokind"
	"github.com/spechtlabs/sigil/internal/kind"
)

// None is the payload of a decision that carries only a reason, such as a
// deny:
//
//	var Deny = policy.NewDecision[policy.None]("deny", "banned", "no_rule_matched")
//
// Payload types are unique within a kind, so None serves one decision of
// it. Another decision without a payload declares an empty struct of its
// own:
//
//	type AuditorData struct{}
type None struct{}

// AnyReason, passed to [NewDecision] among a decision's reasons, makes
// the decision open: a policy may construct it with the declared reasons
// or with any other name, `reason: no_rule_matched | any` in a kind
// file.
//
//	var Route = policy.NewDecision[RouteData]("route", "no_rule_matched", policy.AnyReason)
//
// `any` is a keyword of the language, so no reason can be called that.
const AnyReason = kind.OpenReason

// Decision is a typed handle for one of a kind's decisions: its name, the
// reasons policies may construct it with, and the payload struct as the
// type parameter T. Declare one per decision with [NewDecision], pass them
// to [WithDecisions] or [WithCollect], and read results back with a type
// switch on [Result.Value], or with [Decision.Match] and
// [Decision.MatchAll].
//
// T's tagged fields are the decision's payload fields, which a policy
// sets by name next to the reason when it constructs the decision:
//
//	approve(reason: release_manager, bake: 30m)
//
// A field whose tag carries a default, `policy:"bake,default=1h"`, may be
// left out. Use [None] for a decision without a payload.
//
// T is the decision's identity in Go: a type switch on [Result.Value]
// has one case per payload type, so [NewKind] rejects two decisions of a
// kind with the same T. Two decisions with the same fields declare a
// named type each over one struct, which keeps its fields and tags:
//
//	type ReleaseManagerData GrantData
type Decision[T any] struct {
	name    string
	reasons []string
	open    bool
}

// NewDecision declares the decision called name, with payload struct T
// and its reasons. A constructor in a policy names one of the reasons,
// and any other name is a compile error, so the set is the contract, like
// the payload struct. NewDecision copies reasons.
//
//	var Approve = policy.NewDecision[ApproveData]("approve", "release_manager", "payments_sre")
//
// With [AnyReason] among the reasons the decision is open: a policy may
// also construct it with a reason of its own, and using a reason is what
// declares it. An open decision suits a host that only records the
// reason, such as a router that writes it to a trace. The host reads it
// as a string, from [Result.Reason] or [Entry.Reason]. The reasons listed
// next to AnyReason are still declared: only they can be ranked, made the
// default or the conflict outcome, or named in an exclusive set.
//
//	var Route = policy.NewDecision[RouteData]("route", "no_rule_matched", policy.AnyReason)
func NewDecision[T any](name string, reasons ...string) Decision[T] {
	d := Decision[T]{name: name, reasons: make([]string, 0, len(reasons))}
	for _, r := range reasons {
		if r == AnyReason {
			d.open = true
			continue
		}
		d.reasons = append(d.reasons, r)
	}
	return d
}

// DecisionRef is any [Decision], whatever its payload type. It exists so
// decisions with different payload types can be passed together to
// [WithDecisions], [WithCollect] and [WithPrecedence]. Only Decision
// implements it.
type DecisionRef interface {
	OutcomeRef
	Name() string
	ref() gokind.Decision
}

// OutcomeRef is a decision, or one reason of it, as [WithExclusive] takes
// them: a [Decision] stands for any of its reasons, and an [Outcome] from
// [Decision.Reason] for one. Only those two implement it.
type OutcomeRef interface {
	outcome() kind.Outcome
}

// Outcome is one reason of a decision, a reason handle from
// [Decision.Reason]. It is how Go code names a reason: to rank it with
// [WithReasonPrecedence], make it the default with [WithDefault] or the
// conflict outcome with [WithConflict], declare it exclusive with
// [WithExclusive], and compare a result against it with [Outcome.Is], or
// in a switch on [Result.Why]. Outcome is comparable: two handles are
// equal when they name the same decision and reason. The zero value names
// no reason, and [NewKind] rejects it.
type Outcome struct {
	decision string
	reason   string
}

// Matched is one entry of a decision, with its typed payload, as
// [Decision.MatchAll] returns it. The fields other than Payload are those
// of the [Entry] it came from.
type Matched[T any] struct {
	Payload  T        // the payload struct, defaults filled in
	Reason   string   // the reason the policy gave
	Policy   string   // the policy whose rule produced it; empty for the kind's default and conflict outcome
	Position Position // of the constructor; unknown for the kind's default and conflict outcome
}

// Name returns the decision's name as policies write it, such as
// "approve".
func (d Decision[T]) Name() string { return d.name }

// Reasons returns the reasons the decision declares, in declaration
// order, without [AnyReason]. The slice is a copy.
func (d Decision[T]) Reasons() []string { return append([]string{}, d.reasons...) }

// Open reports whether the decision was declared with [AnyReason], so
// that policies may construct it with reasons it doesn't declare.
func (d Decision[T]) Open() bool { return d.open }

// Reason returns the [Outcome] handle for one of the decision's declared
// reasons. It panics when the decision doesn't declare name, naming the
// nearest declared reason, so a misspelled reason stops the program where
// the handle is declared, like [NewKind], instead of compiling into a
// comparison no result ever satisfies. Declare the handles at package
// level, next to the decision:
//
//	var NoRuleMatched = Deny.Reason("no_rule_matched")
//
// That holds for an open decision too: Reason only knows the reasons the
// decision declares. [Decision.OpenReason] names one a policy declares.
func (d Decision[T]) Reason(name string) Outcome {
	if !slices.Contains(d.reasons, name) {
		panic(undeclaredReason(d.name, name, d.reasons, d.open)) //nolint:nopanic // a misspelled reason is a programming error, caught at init like NewKind's
	}
	return Outcome{decision: d.name, reason: name}
}

// OpenReason returns the [Outcome] handle for a reason of an open
// decision that the decision doesn't have to declare: one a policy
// declares by using it. It is for code that knows a policy's reasons,
// such as a test that compares [Result.Why], or a trusted policy built
// with package build:
//
//	b.Decide(Route.OpenReason("must_not_be_stored"), build.Arg("target", target))
//
// Nothing checks the name against a list, so a misspelled one compiles
// into a comparison no result satisfies. Prefer [Decision.Reason] for the
// reasons the decision declares. A kind's options name only declared
// reasons: [NewKind] rejects the handle of an undeclared one in
// [WithDefault], [WithConflict], [WithReasonPrecedence] and
// [WithExclusive].
//
// OpenReason panics when the decision isn't open, and when name isn't a
// plain identifier, which is all a policy can write.
func (d Decision[T]) OpenReason(name string) Outcome {
	switch {
	case !d.open:
		panic(fmt.Sprintf("policy: decision %s isn't open, so it has no reason beyond the ones it declares (declare it with policy.AnyReason, or use Reason)", d.name)) //nolint:nopanic // a programming error, caught at init like Reason's
	case !(&kind.Decision{Open: true}).TakesReason(name):
		panic(fmt.Sprintf("policy: decision %s: %q can't be a reason (a reason is a plain identifier, not a keyword)", d.name, name)) //nolint:nopanic // a programming error, caught at init like Reason's
	}
	return Outcome{decision: d.name, reason: name}
}

// Match reports whether res's outcome is exactly one entry of d and, if
// so, returns its payload as the decision's struct. It returns the zero T
// and false for a nil res or another decision.
//
// On a [WithCollect] kind without [WithPrecedence], where "the" decision
// isn't defined, Match panics; use [Decision.MatchAll] there. With
// WithPrecedence, it returns false when the top rank holds more than one
// entry.
//
// The result [Policy.Eval] returns alongside an error holds the kind's
// default, or its [WithConflict] outcome after a conflict, so matching
// that decision on it succeeds. Check the error before matching.
func (d Decision[T]) Match(res *Result) (T, bool) {
	e, ok := res.single("Match")
	if !ok || e.Decision != d.name {
		var zero T
		return zero, false
	}
	return e.typed.(T), true
}

// MatchAll returns every entry of decision d in res's outcome, in
// outcome order, with typed payloads. It is how a [WithCollect] kind,
// which can grant a decision more than once, is read. For a
// [WithDecisions] kind that's the winner when it is d, and nothing
// otherwise. It returns nil for a nil res.
func (d Decision[T]) MatchAll(res *Result) []Matched[T] {
	if res == nil {
		return nil
	}
	var out []Matched[T]
	for _, e := range res.Outcome {
		if e.Decision != d.name {
			continue
		}
		out = append(out, Matched[T]{Payload: e.typed.(T), Reason: e.Reason, Policy: e.Policy, Position: e.Position})
	}
	return out
}

// Decision returns the name of the outcome's decision as policies write
// it, such as "deny".
func (o Outcome) Decision() string { return o.decision }

// Name returns the reason's name as policies write it, such as
// "no_rule_matched".
func (o Outcome) Name() string { return o.reason }

// Is reports whether res's outcome is exactly one entry, of o's decision
// with o's reason. It follows [Decision.Match]: a nil res is false, with
// [WithPrecedence] a top rank of more than one entry is false, and on a
// [WithCollect] kind without WithPrecedence it panics; use
// [Decision.MatchAll] there.
//
// The result [Policy.Eval] returns alongside an error holds the kind's
// default, or its [WithConflict] outcome after a conflict, so checking
// for that reason on it succeeds. Check the error first.
func (o Outcome) Is(res *Result) bool {
	e, ok := res.single("Is")
	return ok && e.Why() == o
}

// ref implements DecisionRef.
func (d Decision[T]) ref() gokind.Decision {
	return gokind.Decision{Name: d.name, Payload: reflect.TypeFor[T](), Reasons: d.reasons, Open: d.open}
}

func (d Decision[T]) outcome() kind.Outcome { return kind.Outcome{Decision: d.name} }

func (o Outcome) outcome() kind.Outcome { return kind.Outcome{Decision: o.decision, Reason: o.reason} }

// undeclaredReason is Reason's panic message, with the hint the policy
// checker gives for the same typo in a constructor.
func undeclaredReason(decision, name string, reasons []string, open bool) string {
	help := fmt.Sprintf("%s declares: %s", decision, strings.Join(reasons, ", "))
	if open {
		help += "; OpenReason names a reason a policy declares"
		if len(reasons) == 0 {
			help = decision + " declares none; OpenReason names a reason a policy declares"
		}
	}
	if closest, ok := diag.Nearest(name, reasons); ok {
		help = fmt.Sprintf("did you mean %q? %s", closest, help)
	}
	return fmt.Sprintf("policy: decision %s has no reason %q (%s)", decision, name, help)
}
