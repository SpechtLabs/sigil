package policy_test

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spechtlabs/sigil/pkg/policy"
)

// The README example, as a host writes it.
type (
	Release struct {
		Soak   time.Duration `policy:"soak"`
		Hotfix bool          `policy:"hotfix"`
	}
	Service struct {
		Name   string            `policy:"name"`
		Tier   string            `policy:"tier"`
		Owners []string          `policy:"owners"`
		Labels map[string]string `policy:"labels"`
	}
	Actor struct {
		Name    string   `policy:"name"`
		Teams   []string `policy:"teams"`
		Roles   []string `policy:"roles"`
		Regions []string `policy:"regions"`
	}
	Input struct {
		Release     Release `policy:"release"`
		Service     Service `policy:"service"`
		Actor       Actor   `policy:"actor"`
		Environment string  `policy:"environment"`
	}
	ReviewData struct {
		Approvers []string `policy:"approvers"`
	}
	ApproveData struct {
		Bake time.Duration `policy:"bake,default=1h"`
	}
)

var (
	Deny    = policy.NewDecision[policy.None]("deny", "a", "no_rule_matched", "never", "b", "not_eligible", "soak_too_short", "x")
	Review  = policy.NewDecision[ReviewData]("review", "b", "a", "service_owner")
	Approve = policy.NewDecision[ApproveData]("approve", "owned", "a", "release_manager", "payments_sre")

	Deploy = policy.NewKind[Input]("DeployApproval",
		policy.WithVersion(1),
		policy.WithDecisions(Deny, Review, Approve), // order = precedence
		policy.WithReasonPrecedence(Approve.Reason("release_manager"), Approve.Reason("payments_sre"), Approve.Reason("owned"), Approve.Reason("a")),
		policy.WithDefault(Deny.Reason("no_rule_matched")),
		policy.WithFunc("split", strings.Split),
	)
)

func TestSchema(t *testing.T) {
	want := `kind DeployApproval version 1

type Release {
  soak: duration
  hotfix: bool
}

type Service {
  name: string
  tier: string
  owners: list<string>
  labels: map<string, string>
}

type Actor {
  name: string
  teams: list<string>
  roles: list<string>
  regions: list<string>
}

input release: Release
input service: Service
input actor: Actor
input environment: string

fn split(string, string) -> list<string>

decision deny {
  reason: a | no_rule_matched | never | b | not_eligible | soak_too_short | x
}

decision review {
  reason: b | a | service_owner
  approvers: list<string>
}

decision approve {
  reason: owned | a | release_manager | payments_sre
  bake: duration = 1h
}

collect one
precedence deny > review > approve
precedence approve: release_manager > payments_sre > owned > a

default deny(reason: no_rule_matched)
`
	if got := Deploy.Schema(); got != want {
		t.Errorf("Schema() =\n%s\nwant\n%s", got, want)
	}
	if Deploy.Name() != "DeployApproval" {
		t.Errorf("Name() = %q", Deploy.Name())
	}
	if Review.Name() != "review" {
		t.Errorf("Review.Name() = %q", Review.Name())
	}
}

// TestOptionsCompose checks that the multi-valued options add up: one
// call with several arguments and several calls with one are the same
// kind.
func TestOptionsCompose(t *testing.T) {
	split := policy.NewKind[Input]("DeployApproval",
		policy.WithVersion(1),
		policy.WithDecisions(Deny),
		policy.WithDecisions(Review, Approve),
		policy.WithReasonPrecedence(Approve.Reason("release_manager"), Approve.Reason("payments_sre"), Approve.Reason("owned"), Approve.Reason("a")),
		policy.WithDefault(Deny.Reason("no_rule_matched")),
		policy.WithFunc("split", strings.Split),
	)
	if split.Schema() != Deploy.Schema() {
		t.Errorf("split declarations differ:\n%s\n%s", split.Schema(), Deploy.Schema())
	}

	funcs := policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")),
		policy.WithFunc("upper", strings.ToUpper), policy.WithFunc("lower", strings.ToLower))
	if !strings.Contains(funcs.Schema(), "fn upper(string) -> string\nfn lower(string) -> string\n") {
		t.Errorf("Schema() =\n%s", funcs.Schema())
	}
}

func TestAccepts(t *testing.T) {
	k := policy.NewKind[Input]("K", policy.WithVersion(3), policy.WithAccepts(2), policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")))
	if !strings.HasPrefix(k.Schema(), "kind K version 3, accepts: 2\n") {
		t.Errorf("Schema() =\n%s", k.Schema())
	}
}

// TestOpenDecisionSchema checks that an open decision exports its reason
// list with `any` in the last place, and that the export loads back as
// the same kind.
func TestOpenDecisionSchema(t *testing.T) {
	schema := Routing.Schema()
	for _, want := range []string{
		"decision block {\n  reason: any\n}\n",
		"decision route {\n  reason: pinned | no_rule_matched | any\n  target: string = \"default\"\n}\n",
		"precedence route: pinned > no_rule_matched\n",
		"default route(reason: no_rule_matched)\n",
	} {
		if !strings.Contains(schema, want) {
			t.Errorf("Schema() =\n%s\nwant it to contain\n%s", schema, want)
		}
	}
	// A kind document in a bundle must match the host's kind, so loading
	// the export next to a policy is the round trip.
	_, err := Routing.Load(policy.MapFS(map[string]string{
		"routing.sigil": schema,
		"p.sigil":       "policy p: Routing@1\n\nwhen release.hotfix {\n  block(reason: frozen)\n}\n",
	}), "p")
	if err != nil {
		t.Errorf("the export doesn't load back: %v", err)
	}
}

func TestCollect(t *testing.T) {
	type AccessInput struct {
		Actor Actor `policy:"actor"`
	}
	type AdminData struct {
		TTL time.Duration `policy:"ttl,default=8h"`
	}
	read := policy.NewDecision[policy.None]("read", "engineering_member")
	admin := policy.NewDecision[AdminData]("admin", "platform_member", "oncall")
	access := policy.NewKind[AccessInput]("AccessGrant", policy.WithVersion(1), policy.WithCollect(read), policy.WithCollect(admin))
	want := "kind AccessGrant version 1\n\ntype Actor {\n  name: string\n  teams: list<string>\n  roles: list<string>\n  regions: list<string>\n}\n\ninput actor: Actor\n\ndecision read {\n  reason: engineering_member\n}\n\ndecision admin {\n  reason: platform_member | oncall\n  ttl: duration = 8h\n}\n\ncollect all\n"
	if got := access.Schema(); got != want {
		t.Errorf("Schema() =\n%s\nwant\n%s", got, want)
	}
}

func TestNewKindPanics(t *testing.T) {
	tests := []struct {
		name string
		fn   func()
		want []string // fragments of the panic message
	}{
		{name: "no decisions", fn: func() { policy.NewKind[Input]("K", policy.WithVersion(1)) },
			want: []string{"policy.NewKind(K): invalid kind:", "kind K declares no decisions", "(declare at least one decision)"}},
		{name: "default without every field", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny, Review), policy.WithDefault(Review.Reason("a")))
		}, want: []string{`default: field "approvers" is required and has no value`}},
		{name: "unsupported field", fn: func() {
			type Bad struct {
				N int32 `policy:"n"`
			}
			policy.NewKind[Bad]("K", policy.WithVersion(1), policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")))
		}, want: []string{"n: unsupported type int32"}},
		{name: "decisions and collect mixed", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny), policy.WithCollect(Review))
		}, want: []string{"kind K mixes WithDecisions and WithCollect", "(a kind ranks its decisions with WithDecisions, or applies them all with WithCollect; use one)"}},
		{name: "no version", fn: func() {
			policy.NewKind[Input]("K", policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")))
		}, want: []string{"invalid kind version 0"}},
		{name: "accepts zero", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithAccepts(0), policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")))
		}, want: []string{"kind K accepts version 0, but versions start at 1"}},
		{name: "tag option on an input", fn: func() {
			type Bad struct {
				Env string `policy:"environment,default=\"prod\""`
			}
			policy.NewKind[Bad]("K", policy.WithVersion(1), policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")))
		}, want: []string{`input: field Env has tag option "default=\"prod\"", which only a decision payload field takes`}},
		{name: "reason precedence without reasons", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")),
				policy.WithReasonPrecedence())
		}, want: []string{"WithReasonPrecedence names no reasons (pass one decision's reasons, highest first"}},
		{name: "reason precedence mixes decisions", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny, Approve), policy.WithDefault(Deny.Reason("x")),
				policy.WithReasonPrecedence(Approve.Reason("release_manager"), Approve.Reason("payments_sre"), Deny.Reason("x"),
					Approve.Reason("owned"), Approve.Reason("a")))
		}, want: []string{"precedence approve: reason x belongs to decision deny (a ranking orders the reasons of one decision"}},
		{name: "reason precedence names an undeclared reason", fn: func() {
			// A second handle for approve, declared with a reason the kind's
			// approve lacks, is the one way to reach this through handles.
			other := policy.NewDecision[ApproveData]("approve", "release_manager", "payments_sre", "owned", "a", "lgtm")
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny, Approve), policy.WithDefault(Deny.Reason("x")),
				policy.WithReasonPrecedence(other.Reason("lgtm"), other.Reason("release_manager"), other.Reason("payments_sre"),
					other.Reason("owned"), other.Reason("a")))
		}, want: []string{`precedence approve: names undeclared reason "lgtm"`}},
		{name: "reason precedence misses a reason", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny, Approve), policy.WithDefault(Deny.Reason("x")),
				policy.WithReasonPrecedence(Approve.Reason("release_manager"), Approve.Reason("payments_sre")))
		}, want: []string{`precedence approve: doesn't name reason "owned"`, `precedence approve: doesn't name reason "a"`}},
		{name: "reason precedence of an undeclared decision", fn: func() {
			hold := policy.NewDecision[policy.None]("hold", "freeze")
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")),
				policy.WithReasonPrecedence(hold.Reason("freeze")))
		}, want: []string{`precedence: undeclared decision "hold"`}},
		{name: "reason precedence twice", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")),
				policy.WithReasonPrecedence(Deny.Reason("x")), policy.WithReasonPrecedence(Deny.Reason("x")))
		}, want: []string{"precedence deny is declared twice"}},
		{name: "conflict outcome on a collecting kind", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithCollect(Deny), policy.WithConflict(Deny.Reason("x")))
		}, want: []string{"kind K collects all decisions and can't declare a conflict outcome", "because granting anything on a defect in the policy would fail open"}},
		{name: "conflict outcome without every field", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny, Review), policy.WithDefault(Deny.Reason("x")),
				policy.WithConflict(Review.Reason("a")))
		}, want: []string{`conflict: field "approvers" is required and has no value`}},
		// A kind names only the reasons it declares, on an open decision
		// too, where a policy may name any.
		{name: "default with a reason an open decision doesn't declare", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Block), policy.WithDefault(Block.OpenReason("no_rule_matched")))
		}, want: []string{`default: decision block has no reason "no_rule_matched"`, "(a kind names only the reasons it declares; declare it, like `reason: no_rule_matched | any`)"}},
		{name: "conflict outcome with a reason an open decision doesn't declare", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Route), policy.WithDefault(Route.Reason("no_rule_matched")),
				policy.WithConflict(Route.OpenReason("conflicting_rules")))
		}, want: []string{`conflict: decision route has no reason "conflicting_rules"`, "declare it, like `reason: pinned | no_rule_matched | conflicting_rules | any`"}},
		{name: "reason precedence with a reason an open decision doesn't declare", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Route), policy.WithDefault(Route.Reason("no_rule_matched")),
				policy.WithReasonPrecedence(Route.Reason("pinned"), Route.OpenReason("overflow"), Route.Reason("no_rule_matched")))
		}, want: []string{`precedence route: names undeclared reason "overflow"`, "a reason a policy declares ranks below all of them"}},
		{name: "exclusive with a reason an open decision doesn't declare", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Block, Route), policy.WithDefault(Route.Reason("no_rule_matched")),
				policy.WithExclusive(Block, Route.OpenReason("overflow")))
		}, want: []string{`exclusive: decision route has no reason "overflow"`}},
		{name: "a closed decision without reasons", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithCollect(policy.NewDecision[policy.None]("deny")))
		}, want: []string{"decision deny declares no reasons"}},
		{name: "the zero outcome as conflict outcome", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny), policy.WithDefault(Deny.Reason("x")), policy.WithConflict(policy.Outcome{}))
		}, want: []string{`conflict names undeclared decision ""`}},
		{name: "the zero outcome as default", fn: func() {
			policy.NewKind[Input]("K", policy.WithVersion(1), policy.WithDecisions(Deny), policy.WithDefault(policy.Outcome{}))
		}, want: []string{`default names undeclared decision ""`}},
		{name: "every problem is listed", fn: func() {
			policy.NewKind[Input]("kind", policy.WithDecisions(Deny))
		}, want: []string{`invalid kind name "kind"`, "invalid kind version 0", "kind kind has no default decision"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatal("NewKind did not panic")
				}
				msg, ok := r.(string)
				if !ok {
					t.Fatalf("panic value %T, want string", r)
				}
				for _, w := range tt.want {
					if !strings.Contains(msg, w) {
						t.Errorf("panic message\n%s\nwant it to contain %q", msg, w)
					}
				}
			}()
			tt.fn()
		})
	}
}

func TestPosition(t *testing.T) {
	tests := []struct {
		pos  policy.Position
		want string
	}{
		{policy.Position{}, "-"},
		{policy.Position{Line: 4, Column: 3}, "4:3"},
		{policy.Position{File: "policies.sigil", Document: "payments.production", Line: 42, Column: 5}, "policies.sigil:42:5 (payments.production)"},
		{policy.Position{File: "deploy/production.sigil", Document: "deploy.production", Line: 16, Column: 5}, "deploy/production.sigil:16:5"},
		{policy.Position{File: "/etc/sigil/deploy/production.sigil", Document: "deploy.production", Line: 16, Column: 5}, "/etc/sigil/deploy/production.sigil:16:5"},
		{policy.Position{File: "production.sigil", Document: "deploy.production", Line: 1, Column: 1}, "production.sigil:1:1 (deploy.production)"},
		{policy.Position{Document: "p", Line: 1, Column: 1}, "1:1 (p)"},
	}
	for _, tt := range tests {
		if got := tt.pos.String(); got != tt.want {
			t.Errorf("%+v = %q, want %q", tt.pos, got, tt.want)
		}
	}
}

// TestMatch checks the typed accessors against results of each decision,
// the default, and a collecting kind.
func TestMatch(t *testing.T) {
	ranked := compile(t, Deploy, teamBundle, "payments.production", policy.Params{"approvers": []string{"payments-leads"}, "min_soak": 4 * time.Hour})
	collecting := compile(t, Access, accessBundle, "access.engineering")
	tests := []struct {
		name    string
		res     *policy.Result
		approve any // Approve.Match's payload, or nil when it doesn't match
		review  any
		deny    any
		admins  []string // admin.MatchAll's reasons
		panics  bool     // Match on this result panics
	}{
		{name: "approve wins", res: eval(t, ranked, eligible), approve: ApproveData{Bake: 15 * time.Minute}},
		{name: "review wins", res: eval(t, ranked, with(func(in *Input) { in.Service.Tier = "internal"; in.Actor.Teams = []string{"payments"} })),
			review: ReviewData{Approvers: []string{"payments-leads"}}},
		{name: "deny wins", res: eval(t, ranked, with(func(in *Input) { in.Release.Soak = time.Hour })), deny: policy.None{}},
		{name: "the default", res: eval(t, ranked, with(func(in *Input) { in.Service.Tier = "standard"; in.Actor.Teams = nil })), deny: policy.None{}},
		{name: "nil result", res: nil},
		{name: "collecting kind", res: eval(t, collecting, AccessInput{Actor: Actor{Teams: []string{"platform"}, Roles: []string{"oncall"}}}),
			admins: []string{"platform_member", "oncall"}, panics: true},
		{name: "collecting kind with nothing fired", res: eval(t, collecting, AccessInput{}), admins: nil, panics: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.panics {
				func() {
					defer func() {
						if recover() == nil {
							t.Error("Match on a collecting result didn't panic")
						}
					}()
					Approve.Match(tt.res)
				}()
				var reasons []string
				for _, g := range Admin.MatchAll(tt.res) {
					reasons = append(reasons, g.Reason)
					if g.Payload.TTL == 0 {
						t.Errorf("admin %q has no ttl", g.Reason)
					}
				}
				if !reflect.DeepEqual(reasons, tt.admins) {
					t.Errorf("Admin.MatchAll = %q, want %q", reasons, tt.admins)
				}
				return
			}
			check := func(name string, got any, ok bool, want any) {
				if ok != (want != nil) || (ok && !reflect.DeepEqual(got, want)) {
					t.Errorf("%s.Match = %#v, %v; want %#v", name, got, ok, want)
				}
			}
			a, ok := Approve.Match(tt.res)
			check("Approve", a, ok, tt.approve)
			r, ok := Review.Match(tt.res)
			check("Review", r, ok, tt.review)
			d, ok := Deny.Match(tt.res)
			check("Deny", d, ok, tt.deny)
			if tt.res != nil {
				all := Approve.MatchAll(tt.res)
				if (len(all) == 1) != (tt.approve != nil) {
					t.Errorf("Approve.MatchAll = %+v", all)
				}
			}
		})
	}
}

// TestDiagnostics checks the structured side of a compile error: each
// diagnostic's position, document and hint. The rendered text is pinned
// by the golden tests.
func TestDiagnostics(t *testing.T) {
	tests := []struct {
		name string
		src  string
		root string
		opts []policy.LoadOption
		want []policy.Diagnostic
	}{
		{
			name: "a typo in the second document of a file",
			src:  "policy p: DeployApproval@1\nuse q\nwhen true { deny(reason: a) }\n---\npolicy q: DeployApproval@1\nwhen servce.tier == \"x\" { deny(reason: a) }",
			root: "p",
			want: []policy.Diagnostic{{
				Message:  "unknown name `servce`",
				Help:     "did you mean `service`?",
				Position: policy.Position{Document: "q", Line: 6, Column: 6},
				End:      policy.Position{Line: 6, Column: 12},
			}},
		},
		{
			name: "a missing root has no position",
			src:  "policy p: DeployApproval@1\nwhen true { deny(reason: a) }",
			root: "q",
			want: []policy.Diagnostic{{Message: "bundle has no policy q", Help: "the bundle defines: p"}},
		},
		{
			name: "a nil param value",
			src:  "policy p: DeployApproval@1\nparam a: int\nwhen true { deny(reason: a) }",
			root: "p",
			opts: []policy.LoadOption{policy.Params{"a": nil}},
			want: []policy.Diagnostic{{Message: "param a: expected int, found nil", Help: "Params values are Go values of the shape NewKind accepts for the param's type",
				Position: policy.Position{Document: "p", Line: 2, Column: 1}, End: policy.Position{Line: 2, Column: 13}}},
		},
		{
			name: "every param problem is reported",
			src:  "policy p: DeployApproval@1\nparam a: int\nparam b: duration\nwhen true { deny(reason: a) }",
			root: "p",
			opts: []policy.LoadOption{policy.Params{"c": 1, "b": 2}},
			want: []policy.Diagnostic{ // in param name order
				{Message: "param b: expected duration, found int", Help: "Params values are Go values of the shape NewKind accepts for the param's type",
					Position: policy.Position{Document: "p", Line: 3, Column: 1}, End: policy.Position{Line: 3, Column: 18}},
				{Message: "policy p has no param \"c\"", Help: "p declares: a, b"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Deploy.Compile(tt.src, tt.root, tt.opts...)
			var ce *policy.CompileError
			if !errors.As(err, &ce) {
				t.Fatalf("error = %v, want a *CompileError", err)
			}
			if !reflect.DeepEqual(ce.Diagnostics, tt.want) {
				t.Errorf("Diagnostics = %+v\nwant %+v", ce.Diagnostics, tt.want)
			}
		})
	}
}

// TestParamBounds checks a bound param against its `min` and `max`, each
// of which may be declared without the other, both when Go binds it and
// when another policy passes it in an invocation.
func TestParamBounds(t *testing.T) {
	tests := []struct {
		name   string
		bounds string
		value  string // a duration literal, in both Sigil and Go
		want   string // the diagnostic's message without its prefix; empty when the value is accepted
	}{
		{name: "min only, above", bounds: ", min: 1h", value: "2h"},
		{name: "min only, at the bound", bounds: ", min: 1h", value: "1h"},
		{name: "min only, below", bounds: ", min: 1h", value: "1m", want: "min_soak: 1m is below the minimum 1h"},
		{name: "max only, below", bounds: ", max: 48h", value: "1h"},
		{name: "max only, at the bound", bounds: ", max: 48h", value: "48h"},
		{name: "max only, above", bounds: ", max: 48h", value: "72h", want: "min_soak: 3d is above the maximum 2d"},
		{name: "both, within", bounds: ", min: 1h, max: 48h", value: "4h"},
		{name: "both, below", bounds: ", min: 1h, max: 48h", value: "1m", want: "min_soak: 1m is below the minimum 1h"},
		{name: "both, above", bounds: ", min: 1h, max: 48h", value: "72h", want: "min_soak: 3d is above the maximum 2d"},
		{name: "unbounded", value: "72h"},
	}
	bindings := []struct {
		name    string
		prefix  string // what the diagnostic's message starts with
		compile func(t *testing.T, decl, value string) error
	}{
		{name: "from Go", prefix: "param ", compile: func(t *testing.T, decl, value string) error {
			t.Helper()
			d, err := time.ParseDuration(value)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Deploy.Compile("policy p: DeployApproval@1\n"+decl, "p", policy.Params{"min_soak": d})
			return err
		}},
		{name: "invoked", compile: func(_ *testing.T, decl, value string) error {
			_, err := Deploy.Compile("policy base: DeployApproval@1\n"+decl+"\n---\npolicy p: DeployApproval@1\nuse base\nbase(min_soak: "+value+")", "p")
			return err
		}},
	}
	for _, b := range bindings {
		for _, tt := range tests {
			t.Run(b.name+"/"+tt.name, func(t *testing.T) {
				decl := "param min_soak: duration = 24h" + tt.bounds + "\nwhen release.soak < min_soak { deny(reason: a) }"
				err := b.compile(t, decl, tt.value)
				if tt.want == "" {
					if err != nil {
						t.Fatalf("Compile() = %v, want no error", err)
					}
					return
				}
				var ce *policy.CompileError
				if !errors.As(err, &ce) {
					t.Fatalf("error = %v, want a *CompileError", err)
				}
				if want := b.prefix + tt.want; len(ce.Diagnostics) != 1 || ce.Diagnostics[0].Message != want {
					t.Errorf("Diagnostics = %+v, want one with message %q", ce.Diagnostics, want)
				}
			})
		}
	}
}

// TestEvalContext checks that a done context returns its error with the
// default result, without evaluating.
func TestEvalContext(t *testing.T) {
	p := compile(t, Deploy, teamBundle, "payments.production", policy.Params{"approvers": []string{"a"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := p.Eval(ctx, eligible)
	if !errors.Is(err, context.Canceled) || res.Reason != "no_rule_matched" || len(res.Trace.Candidates) != 0 {
		t.Errorf("Eval with a done context = %+v, %v", res, err)
	}
}

// TestEvalIsConcurrent evaluates one policy from several goroutines under
// the race detector, as a host does after a single compile.
func TestEvalIsConcurrent(t *testing.T) {
	p := compile(t, Deploy, teamBundle, "payments.production", policy.Params{"approvers": []string{"a"}, "min_soak": 4 * time.Hour})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			in := eligible
			if i%2 == 0 {
				in.Release.Soak = time.Hour
			}
			res, err := p.Eval(context.Background(), in)
			if err != nil {
				t.Error(err)
				return
			}
			if (i%2 == 0) != (res.Reason == "soak_too_short") {
				t.Errorf("goroutine %d: %s", i, res.Reason)
			}
		}(i)
	}
	wg.Wait()
}

// compile compiles root from a testdata bundle against k.
func compile[In any](t *testing.T, k *policy.Kind[In], bundle, root string, opts ...policy.LoadOption) *policy.Policy[In] {
	t.Helper()
	p, err := k.Compile(readBundle(t, bundle), root, opts...)
	if err != nil {
		t.Fatalf("Compile:\n%v", err)
	}
	if p.Name() != root {
		t.Errorf("Name() = %q, want %q", p.Name(), root)
	}
	return p
}

// eval evaluates p against input, failing on any error.
func eval[In any](t *testing.T, p *policy.Policy[In], input In) *policy.Result {
	t.Helper()
	res, err := p.Eval(context.Background(), input)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	return res
}

// with returns a copy of the eligible input changed by fn.
func with(fn func(*Input)) Input {
	in := eligible
	in.Service.Labels = maps.Clone(eligible.Service.Labels)
	fn(&in)
	return in
}

// TestHostFunctionPanics checks that a panic in a host function of a kind
// without WithRecoverHostPanics isn't recovered: it propagates out of
// Eval unchanged, for the host to handle.
func TestHostFunctionPanics(t *testing.T) {
	k := policy.NewKind[Input]("Panicky",
		policy.WithVersion(1),
		policy.WithDecisions(Deny, Review, Approve),
		policy.WithDefault(Deny.Reason("no_rule_matched")),
		policy.WithFunc("explode", func(s string) string { panic("kaboom: " + s) }),
	)
	p, err := k.Compile("policy p: Panicky@1\n\nwhen explode(\"x\") == \"\" {\n  approve(reason: a)\n}\n", "p")
	if err != nil {
		t.Fatalf("Compile:\n%v", err)
	}
	defer func() {
		if r := recover(); r != "kaboom: x" {
			t.Errorf("recover() = %v, want the host function's panic value", r)
		}
	}()
	_, _ = p.Eval(context.Background(), eligible)
	t.Error("Eval returned; want the host function's panic to propagate")
}
