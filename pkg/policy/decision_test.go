package policy_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/spechtlabs/sigil/pkg/policy"
)

// TestReason checks the reason handles: a declared reason gives a handle
// that names its decision and reason, and anything else panics with the
// hint the checker gives for the same typo in a policy.
func TestReason(t *testing.T) {
	tests := []struct {
		name   string
		reason string
		panic  string // the panic message; empty when Reason returns
	}{
		{name: "declared", reason: "no_rule_matched"},
		{name: "a typo gets a did-you-mean", reason: "no_rule_mached",
			panic: `policy: decision deny has no reason "no_rule_mached" (did you mean "no_rule_matched"? deny declares: a, no_rule_matched, never, b, not_eligible, soak_too_short, x)`},
		{name: "a case slip gets a did-you-mean", reason: "No_Rule_Matched",
			panic: `policy: decision deny has no reason "No_Rule_Matched" (did you mean "no_rule_matched"? deny declares: a, no_rule_matched, never, b, not_eligible, soak_too_short, x)`},
		{name: "nothing near lists the reasons", reason: "banned",
			panic: `policy: decision deny has no reason "banned" (deny declares: a, no_rule_matched, never, b, not_eligible, soak_too_short, x)`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				r := recover()
				if msg, _ := r.(string); msg != tt.panic || (r == nil) != (tt.panic == "") {
					t.Errorf("Reason(%q) panicked with %v\nwant %q", tt.reason, r, tt.panic)
				}
			}()
			o := Deny.Reason(tt.reason)
			if o.Decision() != "deny" || o.Name() != tt.reason {
				t.Errorf("Reason(%q) = %s, %s", tt.reason, o.Decision(), o.Name())
			}
		})
	}
}

// TestOpenDecision checks a decision declared with AnyReason: what it
// reports about itself, that Reason stays strict about the declared
// reasons, and that OpenReason names any reason a policy can write.
func TestOpenDecision(t *testing.T) {
	if !Route.Open() || !Block.Open() || Deny.Open() {
		t.Errorf("Open() = %v, %v, %v, want true, true, false", Route.Open(), Block.Open(), Deny.Open())
	}
	if got, want := Route.Reasons(), []string{"pinned", "no_rule_matched"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Route.Reasons() = %v, want %v", got, want)
	}
	if got := Block.Reasons(); len(got) != 0 {
		t.Errorf("Block.Reasons() = %v, want none", got)
	}
	// AnyReason opens the decision wherever it stands among the reasons.
	if d := policy.NewDecision[RouteData]("route", policy.AnyReason, "pinned"); !d.Open() || !reflect.DeepEqual(d.Reasons(), []string{"pinned"}) {
		t.Errorf("NewDecision with AnyReason first: Open() = %v, Reasons() = %v", d.Open(), d.Reasons())
	}

	tests := []struct {
		name  string
		fn    func() policy.Outcome
		want  string // decision.reason, when it returns
		panic string // the panic message, when it doesn't
	}{
		{name: "Reason of a declared reason", fn: func() policy.Outcome { return Route.Reason("pinned") }, want: "route.pinned"},
		{name: "Reason of an undeclared reason", fn: func() policy.Outcome { return Route.Reason("fill_bedrock_quota") },
			panic: `policy: decision route has no reason "fill_bedrock_quota" (route declares: pinned, no_rule_matched; OpenReason names a reason a policy declares)`},
		{name: "Reason of a typo", fn: func() policy.Outcome { return Route.Reason("pined") },
			panic: `policy: decision route has no reason "pined" (did you mean "pinned"? route declares: pinned, no_rule_matched; OpenReason names a reason a policy declares)`},
		{name: "Reason on a decision that declares none", fn: func() policy.Outcome { return Block.Reason("sandbox") },
			panic: `policy: decision block has no reason "sandbox" (block declares none; OpenReason names a reason a policy declares)`},
		{name: "OpenReason of a reason a policy declares", fn: func() policy.Outcome { return Route.OpenReason("fill_bedrock_quota") }, want: "route.fill_bedrock_quota"},
		{name: "OpenReason of a declared reason", fn: func() policy.Outcome { return Route.OpenReason("pinned") }, want: "route.pinned"},
		{name: "OpenReason on a decision that declares none", fn: func() policy.Outcome { return Block.OpenReason("sandbox") }, want: "block.sandbox"},
		{name: "OpenReason on a closed decision", fn: func() policy.Outcome { return Deny.OpenReason("banned") },
			panic: "policy: decision deny isn't open, so it has no reason beyond the ones it declares (declare it with policy.AnyReason, or use Reason)"},
		{name: "OpenReason of a keyword", fn: func() policy.Outcome { return Route.OpenReason("any") },
			panic: `policy: decision route: "any" can't be a reason (a reason is a plain identifier, not a keyword)`},
		{name: "OpenReason of text", fn: func() policy.Outcome { return Route.OpenReason("fill the quota") },
			panic: `policy: decision route: "fill the quota" can't be a reason (a reason is a plain identifier, not a keyword)`},
		{name: "OpenReason of nothing", fn: func() policy.Outcome { return Block.OpenReason("") },
			panic: `policy: decision block: "" can't be a reason (a reason is a plain identifier, not a keyword)`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				r := recover()
				if msg, _ := r.(string); msg != tt.panic || (r == nil) != (tt.panic == "") {
					t.Errorf("panicked with %v\nwant %q", r, tt.panic)
				}
			}()
			o := tt.fn()
			if got := o.Decision() + "." + o.Name(); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

// TestOpenDecisionResult checks how a host reads the result of an open
// decision: the reason as a string, and as a handle that equals the one
// OpenReason gives.
func TestOpenDecisionResult(t *testing.T) {
	p := compileSrc(t, Routing, "policy p: Routing@1\n\nwhen release.hotfix {\n  route(reason: fill_bedrock_quota, target: \"bedrock\")\n}\n")
	res, err := p.Eval(t.Context(), Input{Release: Release{Hotfix: true}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != "route" || res.Reason != "fill_bedrock_quota" {
		t.Errorf("result = %s(reason: %s), want route(reason: fill_bedrock_quota)", res.Decision, res.Reason)
	}
	if d, ok := Route.Match(res); !ok || d.Target != "bedrock" {
		t.Errorf("Match() = %+v, %v", d, ok)
	}
	quota := Route.OpenReason("fill_bedrock_quota")
	if res.Why() != quota || !quota.Is(res) {
		t.Errorf("Why() = %v, want %v", res.Why(), quota)
	}
	if Route.Reason("pinned").Is(res) || Route.OpenReason("fill_azure_quota").Is(res) {
		t.Error("Is matched another reason")
	}
	if m := Route.MatchAll(res); len(m) != 1 || m[0].Reason != "fill_bedrock_quota" {
		t.Errorf("MatchAll() = %+v", m)
	}

	// Nothing fired: the default names a declared reason.
	res, err = p.Eval(t.Context(), Input{})
	if err != nil {
		t.Fatal(err)
	}
	if !Route.Reason("no_rule_matched").Is(res) {
		t.Errorf("default = %s(reason: %s)", res.Decision, res.Reason)
	}
}

// TestOutcomeIs checks Is against results of each collect mode. It
// follows Match: exactly one entry with the handle's decision and
// reason, false for a nil result, and a panic where Match panics.
func TestOutcomeIs(t *testing.T) {
	one := compileSrc(t, Deploy, "policy p: DeployApproval@1\n\nwhen release.hotfix {\n  deny(reason: soak_too_short)\n}\n\nwhen release.soak < 1h {\n  approve(reason: a)\n}\n")
	top := compileSrc(t, Reviews, "policy p: Reviews@1\n\n"+
		"when service.tier == \"critical\" {\n  review(reason: security, approvers: [\"security-leads\"])\n}\n\n"+
		"when \"payments\" in service.owners {\n  review(reason: owner, approvers: [\"payments-leads\"])\n}\n")
	all := compileSrc(t, Access, "policy p: AccessGrant@1\n\nwhen \"engineering\" in actor.teams {\n  read(reason: engineering_member)\n}\n")

	var (
		soakTooShort  = Deny.Reason("soak_too_short")
		noRuleMatched = Deny.Reason("no_rule_matched")
		approveA      = Approve.Reason("a")
		denyA         = Deny.Reason("a") // same reason name, other decision
		security      = ReviewAny.Reason("security")
		owner         = ReviewAny.Reason("owner")
	)
	tests := []struct {
		name    string
		res     *policy.Result
		outcome policy.Outcome
		want    bool
		panics  bool
	}{
		// collect one
		{name: "collect one: the winner", res: eval(t, one, Input{Release: Release{Hotfix: true}}), outcome: soakTooShort, want: true},
		{name: "collect one: another reason of the winner", res: eval(t, one, Input{Release: Release{Hotfix: true}}), outcome: noRuleMatched},
		{name: "collect one: the default", res: eval(t, one, Input{Release: Release{Soak: 2 * time.Hour}}), outcome: noRuleMatched, want: true},
		{name: "collect one: the reason under another decision", res: eval(t, one, Input{}), outcome: denyA},
		{name: "collect one: the same reason name", res: eval(t, one, Input{}), outcome: approveA, want: true},

		// collect all with precedence
		{name: "ranked: one entry at the top", res: eval(t, top, Input{Service: Service{Tier: "critical"}}), outcome: security, want: true},
		{name: "ranked: two entries at the top", res: eval(t, top, Input{Service: Service{Tier: "critical", Owners: []string{"payments"}}}), outcome: security},
		{name: "ranked: two entries, the other one", res: eval(t, top, Input{Service: Service{Tier: "critical", Owners: []string{"payments"}}}), outcome: owner},
		{name: "ranked: nothing fired", res: eval(t, top, Input{}), outcome: security},

		// collect all without precedence
		{name: "unranked: an entry", res: eval(t, all, AccessInput{Actor: Actor{Teams: []string{"engineering"}}}), outcome: Read.Reason("engineering_member"), panics: true},
		{name: "unranked: nothing fired", res: eval(t, all, AccessInput{}), outcome: Read.Reason("engineering_member"), panics: true},

		{name: "nil result", outcome: noRuleMatched},
		{name: "the zero outcome", res: eval(t, one, Input{}), outcome: policy.Outcome{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if r := recover(); (r != nil) != tt.panics {
					t.Errorf("recover() = %v, want a panic: %v", r, tt.panics)
				}
			}()
			if got := tt.outcome.Is(tt.res); got != tt.want {
				t.Errorf("%s.%s.Is = %v, want %v", tt.outcome.Decision(), tt.outcome.Name(), got, tt.want)
			}
		})
	}
}

// TestResultValueAndWhy checks Value and Why against results of each
// collect mode. Both read the single winner, like Match: nil and the zero
// Outcome where there is none, and a panic where Match panics.
func TestResultValueAndWhy(t *testing.T) {
	one := compileSrc(t, Deploy, "policy p: DeployApproval@1\n\nwhen release.hotfix {\n  deny(reason: soak_too_short)\n}\n\nwhen release.soak < 1h {\n  approve(reason: a)\n}\n")
	top := compileSrc(t, Reviews, "policy p: Reviews@1\n\n"+
		"when service.tier == \"critical\" {\n  review(reason: security, approvers: [\"security-leads\"])\n}\n\n"+
		"when \"payments\" in service.owners {\n  review(reason: owner, approvers: [\"payments-leads\"])\n}\n")
	all := compileSrc(t, Access, "policy p: AccessGrant@1\n\nwhen \"engineering\" in actor.teams {\n  read(reason: engineering_member)\n}\n")

	tests := []struct {
		name   string
		res    *policy.Result
		value  any
		why    policy.Outcome
		panics bool
	}{
		{name: "collect one: a decision without a payload", res: eval(t, one, Input{Release: Release{Hotfix: true}}), value: policy.None{}, why: Deny.Reason("soak_too_short")},
		{name: "collect one: a payload with its default", res: eval(t, one, Input{}), value: ApproveData{Bake: time.Hour}, why: Approve.Reason("a")},
		{name: "collect one: the default", res: eval(t, one, Input{Release: Release{Soak: 2 * time.Hour}}), value: policy.None{}, why: Deny.Reason("no_rule_matched")},
		{name: "ranked: one entry at the top", res: eval(t, top, Input{Service: Service{Tier: "critical"}}), value: ReviewData{Approvers: []string{"security-leads"}}, why: ReviewAny.Reason("security")},
		{name: "ranked: two entries at the top", res: eval(t, top, Input{Service: Service{Tier: "critical", Owners: []string{"payments"}}})},
		{name: "ranked: nothing fired", res: eval(t, top, Input{})},
		{name: "unranked: an entry", res: eval(t, all, AccessInput{Actor: Actor{Teams: []string{"engineering"}}}), panics: true},
		{name: "unranked: nothing fired", res: eval(t, all, AccessInput{}), panics: true},
		{name: "nil result"},
	}
	for _, tt := range tests {
		for _, method := range []string{"Value", "Why"} {
			t.Run(tt.name+"/"+method, func(t *testing.T) {
				defer func() {
					r := recover()
					if (r != nil) != tt.panics {
						t.Fatalf("recover() = %v, want a panic: %v", r, tt.panics)
					}
					if want := "policy: " + method + " on a collecting kind's result; use MatchAll or range over Outcome"; r != nil && r != want {
						t.Errorf("panic = %v, want %q", r, want)
					}
				}()
				switch method {
				case "Value":
					if got := tt.res.Value(); !reflect.DeepEqual(got, tt.value) {
						t.Errorf("Value() = %#v, want %#v", got, tt.value)
					}
				case "Why":
					if got := tt.res.Why(); got != tt.why {
						t.Errorf("Why() = %s.%s, want %s.%s", got.Decision(), got.Name(), tt.why.Decision(), tt.why.Name())
					}
				}
			})
		}
	}
}

// TestEntryValueAndWhy checks that each entry of a collecting kind's
// outcome gives its own payload and reason, where Result's methods panic.
func TestEntryValueAndWhy(t *testing.T) {
	all := compileSrc(t, Access, "policy p: AccessGrant@1\n\n"+
		"when \"engineering\" in actor.teams {\n  read(reason: engineering_member)\n}\n\n"+
		"when \"platform\" in actor.teams {\n  write(reason: platform_member)\n  admin(reason: oncall, ttl: 1h)\n}\n")
	res := eval(t, all, AccessInput{Actor: Actor{Teams: []string{"engineering", "platform"}}})

	want := []struct {
		value any
		why   policy.Outcome
	}{
		{value: policy.None{}, why: Read.Reason("engineering_member")},
		{value: WriteData{}, why: Write.Reason("platform_member")},
		{value: AdminData{TTL: time.Hour}, why: Admin.Reason("oncall")},
	}
	if len(res.Outcome) != len(want) {
		t.Fatalf("Outcome = %+v, want %d entries", res.Outcome, len(want))
	}
	for i, w := range want {
		e := res.Outcome[i]
		if got := e.Value(); !reflect.DeepEqual(got, w.value) {
			t.Errorf("Outcome[%d].Value() = %#v, want %#v", i, got, w.value)
		}
		if got := e.Why(); got != w.why {
			t.Errorf("Outcome[%d].Why() = %s.%s, want %s.%s", i, got.Decision(), got.Name(), w.why.Decision(), w.why.Name())
		}
	}
}

// compileSrc compiles the policy p from a single-document source.
func compileSrc[In any](t *testing.T, k *policy.Kind[In], src string) *policy.Policy[In] {
	t.Helper()
	p, err := k.Compile(src, "p")
	if err != nil {
		t.Fatalf("Compile:\n%v", err)
	}
	return p
}
