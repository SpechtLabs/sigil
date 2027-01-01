package eval_test

import (
	"testing"

	"github.com/spechtlabs/sigil/internal/gokind"
	"github.com/spechtlabs/sigil/internal/kind"
)

// openOptions declares the Test kind with open reason lists: deny takes
// any reason next to the ones it declares and ranks `b` over `a`, and
// review declares none. An exclusive set names deny's declared `d`.
func openOptions(collect bool) gokind.Options {
	o := testOptions(collect)
	o.Decisions[0].Open = true
	o.Decisions[1] = gokind.Decision{Name: "review", Payload: typeOf[ReviewData](), Open: true}
	o.Rankings = append(o.Rankings, gokind.Ranking{Decision: "deny", Reasons: []string{"b", "a", "d", "not_eligible", "soak_too_short", "no_rule_matched"}})
	o.Exclusive = [][]kind.Outcome{{{Decision: "deny", Reason: "d"}, {Decision: "approve", Reason: "a"}}}
	return o
}

// TestOpenReasons evaluates policies that declare reasons of their own on
// open decisions: such a reason ranks below every reason the kind
// declares, two of them tie, and asserts read them like declared ones.
func TestOpenReasons(t *testing.T) {
	tests := []evalCase{
		{
			name: "a reason the policy declares wins alone", src: "policy p: Test@1\nwhen true { deny(reason: frozen) }",
			want: "deny frozen 2:13 [true] *", winner: "deny frozen", payload: map[string]any{},
		},
		{
			name: "a declared reason outranks the policy's own, whatever the order", src: "policy p: Test@1\nwhen true { deny(reason: frozen) }\nwhen true { deny(reason: no_rule_matched) }",
			want: "deny no_rule_matched 3:13 [true] *\ndeny frozen 2:13 [true]", winner: "deny no_rule_matched", payload: map[string]any{},
		},
		{
			name: "two of the policy's own reasons tie", src: "policy p: Test@1\nwhen true { deny(reason: frozen) }\nwhen true { deny(reason: audit) }",
			want: "deny frozen 2:13 [true]\ndeny audit 3:13 [true]", conflict: "collect one: 2 candidates at the top rank",
		},
		{
			name: "the same reason of the policy's own folds into one", src: "policy p: Test@1\nwhen true { deny(reason: frozen) }\nwhen count > 0 { deny(reason: frozen) }",
			want: "deny frozen 2:13 [true] *\ndeny frozen 3:18 [count > 0]", winner: "deny frozen", payload: map[string]any{},
		},
		{
			name: "a decision without declared reasons ties on every pair", src: "policy p: Test@1\nwhen true { review(reason: security, approvers: [\"x\"]) }\nwhen true { review(reason: owner, approvers: [\"y\"]) }",
			want: "review security 2:13 [true]\nreview owner 3:13 [true]", conflict: "collect one: 2 candidates at the top rank",
		},
		{
			name: "the decision's rank comes before the reason's", src: "policy p: Test@1\nwhen true { review(reason: security, approvers: []) }\nwhen true { deny(reason: frozen) }",
			want: "deny frozen 3:13 [true] *\nreview security 2:13 [true]", winner: "deny frozen", payload: map[string]any{},
		},
		{
			name: "an exclusive set names declared reasons only", src: "policy p: Test@1\nwhen true { deny(reason: frozen) }\nwhen true { approve(reason: a) }",
			want: "deny frozen 2:13 [true] *\napprove a 3:13 [true]", winner: "deny frozen", payload: map[string]any{},
		},
		{
			name: "asserts read a reason the policy declares", src: "policy p: Test@1\n" +
				"assert(\"frozen\", deny.frozen in outcome)\n" +
				"assert(\"narrowed\", any d in outcome.deny.frozen: d.reason == deny.frozen)\n" +
				"assert(\"other\", not (any d in outcome.deny.audit: true))\n" +
				"assert(\"not_declared\", deny.no_rule_matched not in outcome)\n" +
				"when true { deny(reason: frozen) }",
			want: "deny frozen 6:13 [true] *", winner: "deny frozen", payload: map[string]any{},
		},
		{
			name: "an assert on a reason the policy declares fails", src: "policy p: Test@1\nassert(\"never_frozen\", deny.frozen not in outcome)\nwhen true { deny(reason: frozen) }",
			want: "deny frozen 3:13 [true] *", winner: "deny frozen", payload: map[string]any{}, failed: "never_frozen",
		},
		{
			name: "a match arm gives a reason the policy declares", src: "policy p: Test@1\nmatch environment {\n  \"production\" => deny(reason: frozen)\n  _ => deny(reason: audit)\n}",
			want: "deny frozen 3:19 [match environment { \"production\" }] *", winner: "deny frozen", payload: map[string]any{},
		},
		{
			name: "a declared reason outranks the one an arm gives", src: "policy p: Test@1\nmatch environment {\n  \"production\" => deny(reason: frozen)\n}\nwhen true { deny(reason: no_rule_matched) }",
			want: "deny no_rule_matched 5:13 [true] *\ndeny frozen 3:19 [match environment { \"production\" }]", winner: "deny no_rule_matched", payload: map[string]any{},
		},
		{
			name: "an assert reads the reason an arm gave", src: "policy p: Test@1\nassert(\"only_frozen\", deny.frozen in outcome and deny.audit not in outcome)\nmatch environment {\n  \"production\" => deny(reason: frozen)\n  _ => deny(reason: audit)\n}",
			want: "deny frozen 4:19 [match environment { \"production\" }] *", winner: "deny frozen", payload: map[string]any{},
		},
		{
			name: "a collecting kind lists the policy's own reasons after the ranked ones", collect: true,
			src:  "policy p: Test@1\nwhen true {\n  review(reason: owner, approvers: [])\n  deny(reason: frozen)\n  deny(reason: a)\n  deny(reason: audit)\n}",
			want: "deny a 5:3 [true] *\ndeny frozen 4:3 [true] *\ndeny audit 6:3 [true] *\nreview owner 3:3 [true] *", winner: "none",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := compileWith(t, tt.src, openOptions(tt.collect), nil)
			in := input
			out, err := p.Eval(&in)
			if err != nil {
				t.Fatalf("Eval() error: %v", err)
			}
			checkOutcome(t, tt, p, out)
		})
	}
}
