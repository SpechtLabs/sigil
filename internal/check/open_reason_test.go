package check_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/sigil/internal/ast"
	"github.com/spechtlabs/sigil/internal/check"
	"github.com/spechtlabs/sigil/internal/parser"
)

// routing is a kind with an open decision that declares reasons, route,
// one that declares none, note, and a closed one, deny.
const routing = `kind Routing version 1

input model: string
input tenant: string

decision deny {
  reason: blocked | no_rule_matched
}

decision route {
  reason: no_rule_matched | pinned | any
  target: string = "default"
}

decision note {
  reason: any
}

collect all
`

// TestOpenReasons checks what a policy may write for the reason of an
// open decision, where using a reason declares it, and that a closed
// decision of the same kind keeps its rules.
func TestOpenReasons(t *testing.T) {
	tests := []struct {
		name string
		src  string
		errs []string // "line:col: msg"; empty means clean
		help string   // of the first error
	}{
		{name: "a declared reason", src: "when true { route(reason: pinned) }"},
		{name: "a reason the policy declares", src: "when true { route(reason: must_not_be_stored, target: \"bedrock\") }"},
		{name: "a reason on a decision that declares none", src: "when true { note(reason: fill_bedrock_quota) }"},
		{name: "the same reason in two rules", src: "when true { note(reason: quota) }\nwhen model == \"sol\" { note(reason: quota) }"},
		{name: "a reason named like an input", src: "when true { note(reason: tenant) }"},
		{name: "a reason named like a let", src: "let stored = tenant == \"bank\"\nwhen stored { route(reason: stored) }"},
		{name: "a reason named like a decision", src: "when true { note(reason: deny) }"},
		{name: "reason after the payload", src: "when true { route(target: \"azure\", reason: overflow) }"},
		{name: "a closed decision still takes only its reasons", src: "when true { deny(reason: must_not_be_stored) }",
			errs: []string{"2:26: decision deny has no reason `must_not_be_stored`"}, help: "deny declares: blocked, no_rule_matched"},
		{name: "reason missing", src: "when true { route() }",
			errs: []string{"2:13: decision route needs a reason"}, help: "write `route(reason: <reason>)`; route declares: no_rule_matched, pinned, and takes any other reason"},
		{name: "reason missing on a decision that declares none", src: "when true { note() }",
			errs: []string{"2:13: decision note needs a reason"}, help: "write `note(reason: <reason>)`; note takes any reason"},
		{name: "reason as a string", src: "when true { note(reason: \"fill_quota\") }",
			errs: []string{"2:26: decision reason must be a bare name"}, help: "reasons are bare names, not strings; write `reason: fill_quota`"},
		{name: "reason as a string that isn't a name", src: "when true { note(reason: \"fill the quota\") }",
			errs: []string{"2:26: decision reason must be a bare name"}, help: "reasons are bare names, not strings; note takes any reason"},
		{name: "reason as a keyword in a string", src: "when true { route(reason: \"any\") }",
			errs: []string{"2:27: decision reason must be a bare name"}, help: "reasons are bare names, not strings; route declares: no_rule_matched, pinned, and takes any other reason"},
		{name: "reason computed", src: "when true { note(reason: tenant == model) }",
			errs: []string{"2:26: decision reason must be a bare name"}, help: "a reason is a bare name, never computed; put dynamic text in a `detail` field. note takes any reason"},
		{name: "reason as a literal", src: "when true { note(reason: 1) }",
			errs: []string{"2:26: decision reason must be a bare name"}},
		{name: "reason qualified", src: "when true { route(reason: route.overflow) }",
			errs: []string{"2:27: a reason is a bare name"}, help: "write `reason: overflow`"},
		{name: "reason given twice", src: "when true { note(reason: a, reason: b) }",
			errs: []string{"2:29: field \"reason\" is given twice"}, help: "a constructor names one reason"},
		{name: "positional reason", src: "when true { note(fill_quota) }",
			errs: []string{"2:18: the reason is a named argument"}, help: "write `note(reason: fill_quota)`"},
		{name: "positional reason as a string that isn't a name", src: "when true { route(\"fill the quota\") }",
			errs: []string{"2:19: the reason is a named argument"}, help: "write `route(reason: <reason>)`; route declares: no_rule_matched, pinned, and takes any other reason"},

		// Asserts name the reasons of an open decision the same way.
		{name: "decision value with a reason the policy declares", src: "assert(\"stored\", route.must_not_be_stored not in outcome)"},
		{name: "decision value with a declared reason", src: "assert(\"pinned\", route.pinned not in outcome)"},
		{name: "candidates narrowed to a reason the policy declares", src: "assert(\"quota\", all r in outcome.route.fill_quota: r.target == \"bedrock\")"},
		{name: "candidate reason compared with one the policy declares", src: "assert(\"quota\", all n in outcome.note: n.reason != note.blocked)"},
		{name: "candidates narrowed to a payload field", src: "assert(\"target\", any r in outcome.route.target: true)",
			errs: []string{"2:41: decision route has no reason `target`"},
			help: "`target` is a field of each candidate, not of the list; read it per candidate, like `all x in outcome.route: x.target ...`"},
		{name: "decision value with a keyword as its reason", src: "assert(\"any\", route.any not in outcome)",
			errs: []string{"2:21: decision route has no reason `any`"}, help: "route declares: no_rule_matched, pinned, and takes any other reason"},
		{name: "decision value with an unknown reason of a closed decision", src: "assert(\"deny\", deny.stored not in outcome)",
			errs: []string{"2:21: decision deny has no reason `stored`"}, help: "deny declares: blocked, no_rule_matched"},
	}
	k, kerrs := check.LoadKind("routing.sigil", []byte(routing))
	if kerrs != nil {
		t.Fatalf("routing kind: %v", kerrs)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, perrs := parser.ParseFile("p.sigil", []byte("policy p: Routing@1\n"+tt.src))
			if perrs != nil {
				t.Fatalf("parse: %v", perrs)
			}
			c := check.New("p.sigil")
			c.Policy(f.Docs[0].(*ast.PolicyDoc), k)
			errs := c.Errors()
			got := make([]string, len(errs))
			for i, e := range errs {
				got[i] = e.Pos.String() + ": " + e.Msg
			}
			if g, w := strings.Join(got, "\n"), strings.Join(tt.errs, "\n"); g != w {
				t.Errorf("errors:\n%s\nwant:\n%s", g, w)
			}
			if tt.help != "" && (len(errs) == 0 || errs[0].Help != tt.help) {
				var h string
				if len(errs) > 0 {
					h = errs[0].Help
				}
				t.Errorf("help = %q\nwant   %q", h, tt.help)
			}
		})
	}
}

// TestInfoOpenReasons checks that the checker records the reason a
// constructor of an open decision names, declared by the kind or not,
// which the evaluator and the lints read.
func TestInfoOpenReasons(t *testing.T) {
	k, kerrs := check.LoadKind("routing.sigil", []byte(routing))
	if kerrs != nil {
		t.Fatalf("routing kind: %v", kerrs)
	}
	f, perrs := parser.ParseFile("p.sigil", []byte("policy p: Routing@1\nwhen true {\n  route(reason: pinned)\n  route(reason: fill_quota)\n  note(reason: fill_quota)\n}"))
	if perrs != nil {
		t.Fatal(perrs)
	}
	c := check.New("p.sigil")
	c.Policy(f.Docs[0].(*ast.PolicyDoc), k)
	if errs := c.Errors(); errs != nil {
		t.Fatal(errs)
	}
	body := f.Docs[0].(*ast.PolicyDoc).Stmts[0].(*ast.WhenStmt).Body
	for i, want := range []string{"route pinned", "route fill_quota", "note fill_quota"} {
		call := body[i].(*ast.CallStmt)
		d, r := c.Info().Constructors[call], c.Info().Reasons[call]
		if d == nil || r == nil || d.Name+" "+r.Name != want {
			t.Errorf("constructor %d: decision %v, reason %v, want %s", i, d, r, want)
		}
	}
}
