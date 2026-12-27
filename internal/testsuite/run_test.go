package testsuite_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/spechtlabs/sigil/internal/gokind"
	"github.com/spechtlabs/sigil/internal/stub"
	"github.com/spechtlabs/sigil/internal/testsuite"
)

func TestRunCase(t *testing.T) {
	allowAdmin := testsuite.Got{Decision: "allow", Reason: "admin", Position: "p.sigil:3:3", Payload: map[string]any{"ttl": 8 * time.Hour, "scopes": []string{"*"}}}
	read := func(scope string) testsuite.Got {
		return testsuite.Got{Decision: "read", Reason: "member", Position: "r.sigil:1:1", Payload: map[string]any{"scope": scope}}
	}
	write := testsuite.Got{Decision: "write", Reason: "owner", Position: "r.sigil:2:1", Payload: map[string]any{}}
	high := testsuite.Got{Decision: "allow", Reason: "admin", Position: "p.sigil:3:3", Payload: map[string]any{"level": "high"}}

	tests := []struct {
		name   string
		kind   string
		expect testsuite.Expect
		got    testsuite.Outcome
		want   []string // the failures; none when the case passes
	}{
		{
			name:   "decision, reason and payload",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin", Payload: map[string]any{"ttl": "8h", "scopes": []any{"*"}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{allowAdmin}},
		},
		{
			name:   "unlisted payload fields aren't checked",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin", Payload: map[string]any{"scopes": []any{"*"}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{allowAdmin}},
		},
		{
			name:   "wrong reason",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "team_member"},
			got:    testsuite.Outcome{Entries: []testsuite.Got{allowAdmin}},
			want:   []string{"got allow(reason: admin), want allow(reason: team_member)"},
		},
		{
			name:   "wrong payload",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin", Payload: map[string]any{"ttl": "1h", "scopes": []any{"a", "b"}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{allowAdmin}},
			want:   []string{"payload ttl = 8h, want 1h", `payload scopes = ["*"], want ["a", "b"]`},
		},
		{
			name:   "an enum payload",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin", Payload: map[string]any{"level": "high"}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{high}},
		},
		{
			name:   "a wrong enum payload",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin", Payload: map[string]any{"level": "low"}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{high}},
			want:   []string{"payload level = high, want low"},
		},
		{
			name:   "an expected enum payload outside the enum",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin", Payload: map[string]any{"level": "hgh"}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{high}},
			want:   []string{`expected payload level: "hgh" is not a value of Level`},
		},
		{
			name:   "expected payload of the wrong type",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin", Payload: map[string]any{"ttl": 3}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{allowAdmin}},
			want:   []string{"expected payload ttl: expected a duration, found a number"},
		},
		{
			name:   "no decision",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin"},
			want:   []string{"got no decision, want allow(reason: admin)"},
		},
		{
			name:   "an error instead of a decision",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin"},
			got:    testsuite.Outcome{Err: "a conflict (collect one: 2 candidates at the top rank)"},
			want:   []string{"got a conflict (collect one: 2 candidates at the top rank), want allow(reason: admin)"},
		},
		{
			name:   "failing asserts instead of a decision",
			kind:   accessKind,
			expect: testsuite.Expect{Decision: "allow", Reason: "admin"},
			got:    testsuite.Outcome{Asserts: []string{"named"}},
			want:   []string{"got failing asserts named, want allow(reason: admin)"},
		},
		{
			name:   "the runtime error expected",
			kind:   accessKind,
			expect: testsuite.Expect{Error: new("owner failed")},
			got:    testsuite.Outcome{Err: "a runtime error (p.sigil:3:6: host function owner failed: down)", Runtime: "host function owner failed: down"},
		},
		{
			name:   "another runtime error",
			kind:   accessKind,
			expect: testsuite.Expect{Error: new("owner failed")},
			got:    testsuite.Outcome{Err: "a runtime error (p.sigil:3:6: index 3 out of range)", Runtime: "index 3 out of range"},
			want:   []string{`got a runtime error (p.sigil:3:6: index 3 out of range), want a runtime error containing "owner failed"`},
		},
		{
			name:   "a decision instead of a runtime error",
			kind:   accessKind,
			expect: testsuite.Expect{Error: new("owner failed")},
			got:    testsuite.Outcome{Entries: []testsuite.Got{allowAdmin}},
			want:   []string{`got allow(reason: admin), want a runtime error containing "owner failed"`},
		},
		{
			name:   "a conflict instead of a runtime error",
			kind:   accessKind,
			expect: testsuite.Expect{Error: new("candidates")},
			got:    testsuite.Outcome{Err: "a conflict (collect one: 2 candidates at the top rank)"},
			want:   []string{`got a conflict (collect one: 2 candidates at the top rank), want a runtime error containing "candidates"`},
		},
		{
			name:   "asserts in any order",
			kind:   accessKind,
			expect: testsuite.Expect{Asserts: []string{"b", "a"}},
			got:    testsuite.Outcome{Asserts: []string{"a", "b", "a"}},
		},
		{
			name:   "different asserts",
			kind:   accessKind,
			expect: testsuite.Expect{Asserts: []string{"b", "a"}},
			got:    testsuite.Outcome{Asserts: []string{"a"}},
			want:   []string{"got failing asserts a, want a, b"},
		},
		{
			name:   "a decision instead of asserts",
			kind:   accessKind,
			expect: testsuite.Expect{Asserts: []string{"named"}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{{Decision: "deny", Reason: "too_old"}}},
			want:   []string{"got deny(reason: too_old), want failing asserts named"},
		},
		{
			name:   "an outcome instead of asserts",
			kind:   rolesKind,
			expect: testsuite.Expect{Asserts: []string{"named"}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("all"), write}},
			want:   []string{"got the outcome [read(reason: member), write(reason: owner)], want failing asserts named"},
		},
		{
			name:   "outcome in any order",
			kind:   rolesKind,
			expect: testsuite.Expect{Outcome: &[]testsuite.Entry{{Decision: "write", Reason: "owner"}, {Decision: "read", Reason: "member", Payload: map[string]any{"scope": "docs"}}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("docs"), write}},
		},
		{
			name:   "outcome entries matched by payload",
			kind:   rolesKind,
			expect: testsuite.Expect{Outcome: &[]testsuite.Entry{{Decision: "read", Reason: "member", Payload: map[string]any{"scope": "docs"}}, {Decision: "read", Reason: "member", Payload: map[string]any{"scope": "all"}}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("all"), read("docs")}},
		},
		{
			name:   "missing and unexpected entries",
			kind:   rolesKind,
			expect: testsuite.Expect{Outcome: &[]testsuite.Entry{{Decision: "read", Reason: "member", Payload: map[string]any{"scope": "docs"}}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("all"), write}},
			want: []string{
				"missing from the outcome: read(reason: member) {scope: docs}",
				"not expected in the outcome: read(reason: member) at r.sigil:1:1",
				"not expected in the outcome: write(reason: owner) at r.sigil:2:1",
			},
		},
		{
			name:   "empty outcome",
			kind:   rolesKind,
			expect: testsuite.Expect{Outcome: &[]testsuite.Entry{}},
			got:    testsuite.Outcome{},
		},
		{
			name:   "outcome in order",
			kind:   rolesKind,
			expect: testsuite.Expect{OutcomeInOrder: &[]testsuite.Entry{{Decision: "read", Reason: "member", Payload: map[string]any{"scope": "docs"}}, {Decision: "read", Reason: "member"}, {Decision: "write", Reason: "owner"}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("docs"), read("all"), write}},
		},
		{
			name:   "empty outcome in order",
			kind:   rolesKind,
			expect: testsuite.Expect{OutcomeInOrder: &[]testsuite.Entry{}},
			got:    testsuite.Outcome{},
		},
		{
			name:   "outcome in another order",
			kind:   rolesKind,
			expect: testsuite.Expect{OutcomeInOrder: &[]testsuite.Entry{{Decision: "read", Reason: "member"}, {Decision: "write", Reason: "owner"}, {Decision: "read", Reason: "member", Payload: map[string]any{"scope": "docs"}}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("all"), read("docs"), write}},
			want:   []string{"position 2 of the outcome: got read(reason: member) at r.sigil:1:1, want write(reason: owner)"},
		},
		{
			name:   "only the first position that differs",
			kind:   rolesKind,
			expect: testsuite.Expect{OutcomeInOrder: &[]testsuite.Entry{{Decision: "write", Reason: "owner"}, {Decision: "read", Reason: "member"}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("all"), write}},
			want:   []string{"position 1 of the outcome: got read(reason: member) at r.sigil:1:1, want write(reason: owner)"},
		},
		{
			name:   "outcome in order with another payload",
			kind:   rolesKind,
			expect: testsuite.Expect{OutcomeInOrder: &[]testsuite.Entry{{Decision: "read", Reason: "member", Payload: map[string]any{"scope": "docs"}}, {Decision: "read", Reason: "member", Payload: map[string]any{"scope": "all"}}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("all"), read("docs")}},
			want:   []string{`position 1, read(reason: member) at r.sigil:1:1: payload scope = "all", want "docs"`},
		},
		{
			name:   "outcome ends before the expectation",
			kind:   rolesKind,
			expect: testsuite.Expect{OutcomeInOrder: &[]testsuite.Entry{{Decision: "read", Reason: "member"}, {Decision: "write", Reason: "owner"}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("all")}},
			want:   []string{"position 2 of the outcome: got nothing, want write(reason: owner); the outcome has 1 entry"},
		},
		{
			name:   "outcome goes on after the expectation",
			kind:   rolesKind,
			expect: testsuite.Expect{OutcomeInOrder: &[]testsuite.Entry{{Decision: "read", Reason: "member"}}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{read("all"), write}},
			want:   []string{"position 2 of the outcome: got write(reason: owner) at r.sigil:2:1, want nothing; the case expects 1 entry"},
		},
		{
			name:   "something where an empty outcome in order is expected",
			kind:   rolesKind,
			expect: testsuite.Expect{OutcomeInOrder: &[]testsuite.Entry{}},
			got:    testsuite.Outcome{Entries: []testsuite.Got{write}},
			want:   []string{"position 1 of the outcome: got write(reason: owner) at r.sigil:2:1, want nothing; the case expects 0 entries"},
		},
		{
			name:   "an error instead of an outcome in order",
			kind:   rolesKind,
			expect: testsuite.Expect{OutcomeInOrder: &[]testsuite.Entry{{Decision: "read", Reason: "member"}, {Decision: "write", Reason: "owner"}}},
			got:    testsuite.Outcome{Err: "a runtime error (boom)"},
			want:   []string{"got a runtime error (boom), want the outcome [read(reason: member), write(reason: owner)] in that order"},
		},
		{
			name:   "an error instead of an outcome",
			kind:   rolesKind,
			expect: testsuite.Expect{Outcome: &[]testsuite.Entry{{Decision: "write", Reason: "owner"}}},
			got:    testsuite.Outcome{Err: "a runtime error (boom)"},
			want:   []string{"got a runtime error (boom), want the outcome [write(reason: owner)]"},
		},
		{
			name:   "an error instead of an empty outcome",
			kind:   rolesKind,
			expect: testsuite.Expect{Outcome: &[]testsuite.Entry{}},
			got:    testsuite.Outcome{Err: "a runtime error (boom)"},
			want:   []string{"got a runtime error (boom), want the outcome []"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runner(t, tt.kind, nil)
			c := &testsuite.Case{Name: tt.name, Input: map[string]any{}, Expect: tt.expect}
			got := tt.got
			res := r.RunCase(t.Context(), &testsuite.Suite{File: "t_test.yaml"}, c, func(context.Context, reflect.Value) *testsuite.Outcome { return &got })
			if res.Err != nil {
				t.Fatalf("RunCase() error = %v", res.Err)
			}
			var texts []string
			for _, f := range res.Failures {
				texts = append(texts, f.Text)
				if (f.Got == "") != (f.Want == "") {
					t.Errorf("failure %q has got %q and want %q, want both or neither", f.Text, f.Got, f.Want)
				}
			}
			if !reflect.DeepEqual(texts, tt.want) {
				t.Errorf("failures =\n%q\nwant\n%q", texts, tt.want)
			}
			if res.Passed() != (len(tt.want) == 0) {
				t.Errorf("Passed() = %v", res.Passed())
			}
		})
	}
}

// TestRunCaseInput checks that the input reaches the evaluation decoded,
// and that one that can't be read or decoded stops the case.
func TestRunCaseInput(t *testing.T) {
	fsys := fstest.MapFS{"testdata/in.json": {Data: []byte(`{"user": {"name": "ada"}, "age": "2d"}`)}}
	tests := []struct {
		name string
		c    testsuite.Case
		err  string
		help string
	}{
		{name: "inline", c: testsuite.Case{Input: map[string]any{"user": map[string]any{"name": "ada"}, "age": "2d"}}},
		{name: "from a file", c: testsuite.Case{InputFile: "testdata/in.json"}},
		{name: "missing file", c: testsuite.Case{InputFile: "testdata/nope.json"}, err: "input_file testdata/nope.json couldn't be read"},
		{name: "unknown field", c: testsuite.Case{Input: map[string]any{"user": map[string]any{"nme": "ada"}}}, err: `input user.nme: unknown field "nme" on type User`, help: `did you mean "name"?`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runner(t, accessKind, fsys)
			c := tt.c
			c.Name, c.Line = tt.name, 7
			c.Expect = testsuite.Expect{Decision: "deny", Reason: "too_old"}
			var seen reflect.Value
			res := r.RunCase(t.Context(), &testsuite.Suite{File: "t_test.yaml"}, &c, func(_ context.Context, in reflect.Value) *testsuite.Outcome {
				seen = in
				return &testsuite.Outcome{Entries: []testsuite.Got{{Decision: "deny", Reason: "too_old"}}}
			})
			if tt.err != "" {
				if res.Err == nil || !strings.Contains(res.Err.Error(), tt.err) || res.Passed() {
					t.Fatalf("RunCase() error = %v, want %q", res.Err, tt.err)
				}
				if !strings.HasPrefix(res.Err.Error(), `t_test.yaml:7: case "`+tt.name+`": `) {
					t.Errorf("error = %q, want the file, line and case", res.Err.Error())
				}
				if !strings.Contains(res.Err.Display(), tt.help) {
					t.Errorf("Display() = %q, want %q", res.Err.Display(), tt.help)
				}
				return
			}
			if !res.Passed() {
				t.Fatalf("RunCase() = %v, %v", res.Err, res.Failures)
			}
			age := seen.FieldByIndex(r.Binding.Fields[".age"]).Interface()
			if age != 48*time.Hour {
				t.Errorf("age = %v, want 48h", age)
			}
		})
	}
}

// TestRunnerBind checks which binding a case evaluates with: the
// runner's, the suite's stubs, or the case's replacing them per function.
func TestRunnerBind(t *testing.T) {
	src := `policy: p
stubs:
  owner: {returns: suite}
  teams: {returns: [suite]}
cases:
  - name: own
    input: {}
    stubs:
      owner: {returns: case}
    expect: {decision: deny, reason: too_old}
  - name: shared
    input: {}
    expect: {decision: deny, reason: too_old}
`
	r := runner(t, accessKind, nil)
	s, perr := testsuite.Parse("t_test.yaml", []byte(src))
	if perr != nil {
		t.Fatal(perr)
	}
	call := func(b *gokind.Binding, fn string) string {
		t.Helper()
		out := b.Funcs[fn].Call([]reflect.Value{reflect.ValueOf("x")})
		if err, _ := reflect.TypeAssert[error](out[1]); err != nil {
			return "error"
		}
		if out[0].Kind() == reflect.Slice {
			return out[0].Index(0).String()
		}
		return out[0].String()
	}
	tests := []struct {
		name         string
		suite        *testsuite.Suite
		c            *testsuite.Case
		owner, teams string // what each function returns under the binding
	}{
		{name: "no stubs", suite: &testsuite.Suite{File: "t_test.yaml"}, owner: "error", teams: "error"},
		{name: "the suite's", suite: s, owner: "suite", teams: "suite"},
		{name: "a case without stubs", suite: s, c: s.Cases[1], owner: "suite", teams: "suite"},
		{name: "a case's own", suite: s, c: s.Cases[0], owner: "case", teams: "suite"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := r.Bind(tt.suite, tt.c)
			if err != nil {
				t.Fatal(err)
			}
			if len(tt.suite.Stubs) == 0 && b != r.Binding {
				t.Error("Bind without stubs didn't return the runner's binding")
			}
			if got := call(b, "owner"); got != tt.owner {
				t.Errorf("owner = %s, want %s", got, tt.owner)
			}
			if got := call(b, "teams"); got != tt.teams {
				t.Errorf("teams = %s, want %s", got, tt.teams)
			}
		})
	}

	bad := &testsuite.Suite{File: "t_test.yaml", Stubs: stub.Set{"nope": {Name: "nope", Line: 3, Error: "x"}}}
	for _, c := range []*testsuite.Case{nil, {Name: "c"}} {
		_, err := r.Bind(bad, c)
		want := "t_test.yaml:3: the kind has no host function nope to stub"
		if c != nil {
			want = `t_test.yaml:3: case "c": the kind has no host function nope to stub`
		}
		if err == nil || err.Error() != want || err.Help == "" {
			t.Errorf("Bind(%v) error = %v, want %q", c, err, want)
		}
	}
}

func TestErrorFormat(t *testing.T) {
	tests := []struct {
		err     testsuite.Error
		want    string
		display string
	}{
		{err: testsuite.Error{File: "a_test.yaml", Msg: "bad"}, want: "a_test.yaml: bad", display: "a_test.yaml: bad"},
		{err: testsuite.Error{File: "a_test.yaml", Line: 3, Case: "c", Msg: "bad", Help: "fix"}, want: `a_test.yaml:3: case "c": bad`, display: `a_test.yaml:3: case "c": bad (fix)`},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("Error() = %q, want %q", got, tt.want)
		}
		if got := tt.err.Display(); got != tt.display {
			t.Errorf("Display() = %q, want %q", got, tt.display)
		}
		if (len(tt.err.Advice()) == 0) != (tt.err.Help == "") || tt.err.Cause() != nil {
			t.Errorf("Advice() = %v, Cause() = %v", tt.err.Advice(), tt.err.Cause())
		}
	}
}

func runner(t *testing.T, src string, fsys fstest.MapFS) *testsuite.Runner {
	t.Helper()
	k := loadKind(t, src)
	return &testsuite.Runner{Kind: k, Binding: gokind.Synthesize(k), FS: fsys}
}

func TestFailureString(t *testing.T) {
	f := testsuite.Failure{Text: "got a, want b", Got: "a", Want: "b"}
	if got := f.String(); got != "got a, want b" {
		t.Errorf("String() = %q", got)
	}
}

// TestRunCaseErrorDetail checks that an error with a detail is named in
// Got, and its detail and help kept apart for the report.
func TestRunCaseErrorDetail(t *testing.T) {
	r := runner(t, accessKind, nil)
	c := &testsuite.Case{Name: "c", Input: map[string]any{}, Expect: testsuite.Expect{Decision: "allow", Reason: "admin"}}
	res := r.RunCase(t.Context(), &testsuite.Suite{File: "t_test.yaml"}, c, func(context.Context, reflect.Value) *testsuite.Outcome {
		return &testsuite.Outcome{Err: "a runtime error", Runtime: "host function owner failed: down", Detail: "p.sigil:3:6: host function owner failed: down", Help: "stub it"}
	})
	want := testsuite.Failure{
		Text:   "got a runtime error (p.sigil:3:6: host function owner failed: down), want allow(reason: admin)",
		Got:    "a runtime error",
		Want:   "allow(reason: admin)",
		Detail: "p.sigil:3:6: host function owner failed: down",
		Help:   "stub it",
	}
	if len(res.Failures) != 1 || res.Failures[0] != want {
		t.Errorf("Failures = %#v, want %#v", res.Failures, want)
	}
}
