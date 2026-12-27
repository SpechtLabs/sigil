package testsuite_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spechtlabs/sigil/internal/check"
	"github.com/spechtlabs/sigil/internal/kind"
	"github.com/spechtlabs/sigil/internal/testsuite"
)

// accessKind collects one decision; rolesKind collects all.
const (
	accessKind = `kind Access version 1

enum Level: low | high

type User {
  name: string
  admin: bool
}

input user: User
input age: duration

fn owner(string) -> string
fn teams(string) -> list<string>

decision deny {
  reason: too_old | no_rule_matched
}

decision allow {
  reason: admin | team_member
  ttl: duration = 1h
  scopes: list<string> = []
  level: Level = low
}

collect one
precedence deny > allow

default deny(reason: no_rule_matched)
`
	rolesKind = `kind Roles version 1

input user: string

decision read {
  reason: member
  scope: string = "all"
}

decision write {
  reason: owner
}

collect all
`
	// routingKind's decisions take reasons a policy declares: route next
	// to the two it declares itself, block with none of its own.
	routingKind = `kind Routing version 1

input model: string

decision block {
  reason: any
}

decision route {
  reason: pinned | no_rule_matched | any
  target: string = "default"
}

collect one
precedence block > route

default route(reason: no_rule_matched)
`
)

func TestIsTestFile(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: "main_test.yaml", want: true},
		{name: "deploy/main_test.yml", want: true},
		{name: "main.yaml"},
		{name: "main_test.json"},
		{name: "main.sigil"},
	}
	for _, tt := range tests {
		if got := testsuite.IsTestFile(tt.name); got != tt.want {
			t.Errorf("IsTestFile(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name   string
		src    string
		err    string
		policy string
		lines  []int
	}{
		{
			name: "cases and their lines",
			src: `policy: access.main
cases:
  - name: first
    input: {}
    expect: {decision: deny, reason: no_rule_matched}

  - name: second
    input_file: in.json
    expect:
      asserts: [named]
`,
			policy: "access.main",
			lines:  []int{3, 7},
		},
		{name: "unknown key", src: "policy: p\ncases:\n  - name: a\n    expects: {}\n", err: `line 4: unknown key "expects" in a case`},
		{name: "unknown top-level key", src: "policy: p\ntests: []\n", err: `line 2: unknown key "tests" in the file`},
		{name: "no policy", src: "cases: []\n", err: "the test file names no policy"},
		{name: "the roots of a kind", src: "roots: Access\ncases:\n  - name: first\n    input: {}\n    expect: {decision: deny, reason: no_rule_matched}\n", policy: "roots:Access", lines: []int{3}},
		{name: "a policy and roots", src: "policy: p\nroots: Access\ncases: []\n", err: "the test file names a policy and the roots of a kind"},
		{name: "empty file", src: "", err: "not a valid test file"},
		{name: "not YAML", src: "policy: [\n", err: "not a valid test file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := testsuite.Parse("main_test.yaml", []byte(tt.src))
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("Parse() error = %v, want %q", err, tt.err)
				}
				if len(err.Advice()) == 0 {
					t.Error("Parse() error has no advice")
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}
			if s.Target() != tt.policy || s.File != "main_test.yaml" {
				t.Errorf("Parse() = policy %q, file %q", s.Policy, s.File)
			}
			for i, c := range s.Cases {
				if c.Line != tt.lines[i] {
					t.Errorf("case %d line = %d, want %d", i, c.Line, tt.lines[i])
				}
			}
		})
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name  string
		kind  string
		cases string
		errs  []string // substrings of the errors, in order; none when valid
	}{
		{name: "valid decision", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {decision: allow, reason: admin, payload: {ttl: 8h}}`},
		{name: "valid outcome", kind: rolesKind, cases: `
  - name: a
    input: {}
    expect:
      outcome: [{decision: read, reason: member}]`},
		{name: "valid empty outcome", kind: rolesKind, cases: `
  - name: a
    input: {}
    expect: {outcome: []}`},
		{name: "valid asserts", kind: accessKind, cases: `
  - name: a
    input_file: in.json
    expect: {asserts: [named]}`},
		{name: "no name", kind: accessKind, cases: `
  - input: {}
    expect: {decision: deny, reason: too_old}`, errs: []string{"case has no name"}},
		{name: "duplicate name", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {decision: deny, reason: too_old}
  - name: a
    input: {}
    expect: {decision: deny, reason: too_old}`, errs: []string{`case "a" is defined twice`}},
		{name: "input and input_file", kind: accessKind, cases: `
  - name: a
    input: {}
    input_file: in.json
    expect: {decision: deny, reason: too_old}`, errs: []string{"exactly one of input and input_file"}},
		{name: "no input", kind: accessKind, cases: `
  - name: a
    expect: {decision: deny, reason: too_old}`, errs: []string{"exactly one of input and input_file"}},
		{name: "no expectation", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {}`, errs: []string{"exactly one of decision, outcome, outcome_in_order, asserts and error"}},
		{name: "several forms", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {decision: deny, reason: too_old, asserts: [x]}`, errs: []string{"exactly one of decision, outcome, outcome_in_order, asserts and error"}},
		{name: "valid outcome in order", kind: rolesKind, cases: `
  - name: c
    input: {}
    expect:
      outcome_in_order: [{decision: read, reason: member}, {decision: write, reason: owner}]`},
		{name: "valid empty outcome in order", kind: rolesKind, cases: `
  - name: c
    input: {}
    expect: {outcome_in_order: []}`},
		{name: "outcome in order on collect one", kind: accessKind, cases: `
  - name: c
    input: {}
    expect: {outcome_in_order: [{decision: deny, reason: too_old}]}`, errs: []string{"outcome_in_order is for collect all kinds, and Access collects one"}},
		{name: "outcome both ways", kind: rolesKind, cases: `
  - name: c
    input: {}
    expect: {outcome: [], outcome_in_order: []}`, errs: []string{"exactly one of decision, outcome, outcome_in_order, asserts and error"}},
		{name: "unknown entry of an outcome in order", kind: rolesKind, cases: `
  - name: c
    input: {}
    expect: {outcome_in_order: [{decision: raed, reason: member}, {decision: read, reason: membr}]}`, errs: []string{`the kind has no decision "raed"`, `decision read has no reason "membr"`}},
		{name: "outcome on collect one", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {outcome: [{decision: deny, reason: too_old}]}`, errs: []string{"outcome is for collect all kinds, and Access collects one"}},
		{name: "decision on collect all", kind: rolesKind, cases: `
  - name: a
    input: {}
    expect: {decision: read, reason: member}`, errs: []string{"Roles collects all, so expect an outcome"}},
		{name: "unknown decision", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {decision: alow, reason: admin}`, errs: []string{`the kind has no decision "alow"`}},
		{name: "no reason", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {decision: allow}`, errs: []string{"expected allow has no reason"}},
		{name: "unknown reason", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {decision: allow, reason: admn}`, errs: []string{`decision allow has no reason "admn"`}},
		{name: "a declared reason of an open decision", kind: routingKind, cases: `
  - name: a
    input: {}
    expect: {decision: route, reason: pinned}`},
		{name: "a reason a policy declares", kind: routingKind, cases: `
  - name: a
    input: {}
    expect: {decision: route, reason: fill_bedrock_quota, payload: {target: bedrock}}
  - name: b
    input: {}
    expect: {decision: block, reason: sandbox}`},
		{name: "no reason on an open decision", kind: routingKind, cases: `
  - name: a
    input: {}
    expect: {decision: block}`, errs: []string{"expected block has no reason"}},
		{name: "a keyword as the reason of an open decision", kind: routingKind, cases: `
  - name: a
    input: {}
    expect: {decision: route, reason: any}`, errs: []string{`decision route can't have the reason "any"`}},
		{name: "text as the reason of an open decision", kind: routingKind, cases: `
  - name: a
    input: {}
    expect: {decision: block, reason: no models here}`, errs: []string{`decision block can't have the reason "no models here"`}},
		{name: "unknown payload field", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {decision: allow, reason: admin, payload: {tll: 1h}}`, errs: []string{`decision allow has no payload field "tll"`}},
		{name: "unknown outcome entry", kind: rolesKind, cases: `
  - name: a
    input: {}
    expect: {outcome: [{decision: raed, reason: member}, {reason: owner}]}`, errs: []string{`the kind has no decision "raed"`, "expected decision has no name"}},
		{name: "empty asserts", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {asserts: []}`, errs: []string{"asserts is empty"}},
		{name: "valid error", kind: rolesKind, cases: `
  - name: a
    input: {}
    expect: {error: host function owner failed}`},
		{name: "error and a decision", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {error: failed, decision: deny, reason: too_old}`, errs: []string{"exactly one of decision, outcome, outcome_in_order, asserts and error"}},
		{name: "error and a payload", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {error: failed, payload: {ttl: 1h}}`, errs: []string{"exactly one of decision, outcome, outcome_in_order, asserts and error"}},
		{name: "empty error", kind: accessKind, cases: `
  - name: a
    input: {}
    expect: {error: ""}`, errs: []string{"error is empty"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, perr := testsuite.Parse("main_test.yaml", []byte("policy: p\ncases:"+tt.cases+"\n"))
			if perr != nil {
				t.Fatalf("Parse: %v", perr)
			}
			errs := s.Validate(loadKind(t, tt.kind))
			if len(errs) != len(tt.errs) {
				t.Fatalf("Validate() = %v, want %d errors %q", errs, len(tt.errs), tt.errs)
			}
			for i, e := range errs {
				if !strings.Contains(e.Error(), tt.errs[i]) {
					t.Errorf("error %d = %q, want %q", i, e.Error(), tt.errs[i])
				}
				if !strings.HasPrefix(e.Error(), "main_test.yaml:") {
					t.Errorf("error %d = %q, want the file and line", i, e.Error())
				}
			}
		})
	}
}

// TestValidateStubs checks the suite's stubs and each case's own against
// the kind, each problem at its stub's line.
func TestValidateStubs(t *testing.T) {
	tests := []struct {
		name string
		src  string
		errs []string // the errors, in order; none when valid
	}{
		{name: "valid", src: `policy: p
stubs:
  owner: {returns: ada}
cases:
  - name: a
    input: {}
    stubs:
      teams:
        calls:
          - {args: [ada], returns: [platform]}
    expect: {decision: deny, reason: too_old}
`},
		{name: "suite and case problems", src: `policy: p
stubs:
  ownr: {returns: ada}
cases:
  - name: a
    input: {}
    stubs:
      teams: {returns: platform}
    expect: {decision: deny, reason: too_old}
  - name: b
    input: {}
    stubs:
      owner:
        calls:
          - {args: [], returns: ada}
    expect: {decision: deny, reason: too_old}
`, errs: []string{
			"main_test.yaml:3: the kind has no host function ownr to stub",
			`main_test.yaml:8: case "a": stub teams: returns: expected a list<string>, found a string`,
			`main_test.yaml:15: case "b": stub owner: call 1 passes 0 args, but owner takes 1`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, perr := testsuite.Parse("main_test.yaml", []byte(tt.src))
			if perr != nil {
				t.Fatalf("Parse: %v", perr)
			}
			errs := s.Validate(loadKind(t, accessKind))
			got := make([]string, len(errs))
			for i, e := range errs {
				got[i] = e.Error()
				if e.Help == "" {
					t.Errorf("%s has no help", e)
				}
			}
			if strings.Join(got, "\n") != strings.Join(tt.errs, "\n") {
				t.Errorf("Validate() =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(tt.errs, "\n  "))
			}
		})
	}
}

// TestValidateHints checks that misspelled names get a did-you-mean.
func TestValidateHints(t *testing.T) {
	src := `policy: p
cases:
  - name: a
    input: {}
    expect: {decision: allow, reason: admn, payload: {}}
  - name: b
    input: {}
    expect: {decision: allow, reason: admin, payload: {tll: 1h}}
  - name: c
    input: {}
    expect: {decision: alow, reason: admin}
`
	s, perr := testsuite.Parse("t_test.yaml", []byte(src))
	if perr != nil {
		t.Fatal(perr)
	}
	errs := s.Validate(loadKind(t, accessKind))
	want := []string{`did you mean "admin"?`, `did you mean "ttl"?`, `did you mean "allow"?`}
	if len(errs) != len(want) {
		t.Fatalf("Validate() = %v", errs)
	}
	for i, e := range errs {
		if !strings.Contains(e.Display(), want[i]) {
			t.Errorf("error %d = %q, want %q", i, e.Display(), want[i])
		}
	}
}

// TestValidateOpenReasonHints checks the help of the two problems an
// expected reason of an open decision can have.
func TestValidateOpenReasonHints(t *testing.T) {
	src := `policy: p
cases:
  - name: a
    input: {}
    expect: {decision: block}
  - name: b
    input: {}
    expect: {decision: route, reason: any}
`
	s, perr := testsuite.Parse("t_test.yaml", []byte(src))
	if perr != nil {
		t.Fatal(perr)
	}
	errs := s.Validate(loadKind(t, routingKind))
	want := []string{
		`t_test.yaml:3: case "a": expected block has no reason (asserting the reason catches a decision made for the wrong reason; block takes any reason)`,
		`t_test.yaml:6: case "b": decision route can't have the reason "any" (a reason is a plain identifier, not a keyword; route declares: pinned, no_rule_matched, and takes any other reason)`,
	}
	if len(errs) != len(want) {
		t.Fatalf("Validate() = %v", errs)
	}
	for i, e := range errs {
		if e.Display() != want[i] {
			t.Errorf("error %d = %q, want %q", i, e.Display(), want[i])
		}
	}
}

func TestReadInput(t *testing.T) {
	fsys := fstest.MapFS{
		"deploy/testdata/in.json":  {Data: []byte(`{"n": 12345678901234567890, "x": 1}`)},
		"deploy/testdata/in.yaml":  {Data: []byte("n: 3\nuser: {name: ada}\n")},
		"deploy/testdata/bad.json": {Data: []byte(`{`)},
	}
	s := &testsuite.Suite{File: "deploy/main_test.yaml"}

	t.Run("inline", func(t *testing.T) {
		raw, err := s.ReadInput(fsys, &testsuite.Case{Input: map[string]any{"a": 1}})
		if err != nil || raw.(map[string]any)["a"] != 1 {
			t.Errorf("ReadInput() = %v, %v", raw, err)
		}
	})
	t.Run("json keeps numbers exact", func(t *testing.T) {
		raw, err := s.ReadInput(fsys, &testsuite.Case{InputFile: "testdata/in.json"})
		if err != nil {
			t.Fatal(err)
		}
		if n := raw.(map[string]any)["n"]; n != json.Number("12345678901234567890") {
			t.Errorf("n = %#v, want a json.Number", n)
		}
	})
	t.Run("yaml by extension", func(t *testing.T) {
		raw, err := s.ReadInput(fsys, &testsuite.Case{InputFile: "testdata/in.yaml"})
		if err != nil {
			t.Fatal(err)
		}
		if n := raw.(map[string]any)["n"]; n != 3 {
			t.Errorf("n = %#v, want 3", n)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		_, err := s.ReadInput(fsys, &testsuite.Case{Name: "c", Line: 4, InputFile: "nope.json"})
		if err == nil || err.Error() != `deploy/main_test.yaml:4: case "c": input_file nope.json couldn't be read` {
			t.Errorf("ReadInput() error = %v", err)
		}
	})
	t.Run("invalid file", func(t *testing.T) {
		_, err := s.ReadInput(fsys, &testsuite.Case{InputFile: "testdata/bad.json"})
		if err == nil || !strings.Contains(err.Error(), "input_file testdata/bad.json isn't valid") {
			t.Errorf("ReadInput() error = %v", err)
		}
	})
}

func loadKind(t *testing.T, src string) *kind.Kind {
	t.Helper()
	k, errs := check.LoadKind("kind.sigil", []byte(src))
	if errs != nil {
		t.Fatalf("LoadKind: %v", errs)
	}
	return k
}

// TestParseStubErrors checks that Parse reports every stub of the wrong
// shape, the file's and each case's, in line order.
func TestParseStubErrors(t *testing.T) {
	src := `policy: p
stubs:
  owner: {}
cases:
  - name: a
    stubs:
      owner: {returns: a, error: b}
  - name: b
    stubs:
      teams:
        retrns: x
  - stubs:
      owner: []
`
	_, err := testsuite.Parse("main_test.yaml", []byte(src))
	errs, ok := err.(testsuite.Errors)
	if !ok {
		t.Fatalf("Parse() error = %#v, want testsuite.Errors", err)
	}
	want := []string{
		"main_test.yaml:3: stub owner gives no result",
		`main_test.yaml:7: case "a": stub owner gives both returns and error`,
		`main_test.yaml:10: case "b": stub teams gives no result`,
		`main_test.yaml:11: case "b": stub teams: unknown key "retrns"`,
		"main_test.yaml:13: stub owner must be an object with returns, error, calls",
	}
	if got := strings.Split(errs.Error(), "\n"); !reflect.DeepEqual(got, want) {
		t.Errorf("Parse() errors =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if len(errs.Advice()) != 4 || errs.Cause() != nil {
		t.Errorf("Advice() = %q, Cause() = %v; want each help once", errs.Advice(), errs.Cause())
	}
	if lines := strings.Split(errs.Display(), "\n"); len(lines) != 5 || !strings.HasSuffix(lines[0], "(give `returns:` for the result of every call, `error:` for a call that fails, or `calls:` to answer particular args)") {
		t.Errorf("Display() = %q", errs.Display())
	}
}
