package eval_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/sigil/internal/ast"
	"github.com/spechtlabs/sigil/internal/check"
	"github.com/spechtlabs/sigil/internal/eval"
	"github.com/spechtlabs/sigil/internal/gokind"
	"github.com/spechtlabs/sigil/internal/kind"
	"github.com/spechtlabs/sigil/internal/parser"
)

// sources is a set of checked documents by name, which links the
// documents a root imports.
type sources map[string]*eval.Source

func (s sources) Source(name string) (*eval.Source, bool) {
	src, ok := s[name]
	return src, ok
}

// checkAll parses the files, each one document, and checks them in the
// order given against the kind, so a later one can import an earlier.
func checkAll(t *testing.T, k *kind.Kind, order []string, files map[string]string) sources {
	t.Helper()
	out := sources{}
	exported := map[string]*check.Exported{}
	for _, file := range order {
		f, perrs := parser.ParseFile(file, []byte(files[file]))
		if perrs != nil {
			t.Fatal(perrs)
		}
		doc := f.Docs[0].(*ast.PolicyDoc)
		c := check.New(file)
		c.Resolver = func(name string) (*check.Exported, bool) {
			e, ok := exported[name]
			return e, ok
		}
		c.Policy(doc, k)
		if errs := c.Errors(); errs != nil {
			t.Fatalf("check %s: %v", file, errs)
		}
		name := doc.Name.String()
		exported[name] = c.Exported()
		out[name] = &eval.Source{Doc: doc, Info: c.Info(), File: file, Src: []byte(files[file])}
	}
	return out
}

// TestCompileRoots compiles the union of several roots and checks that
// it evaluates as a policy that invokes each of them would, with the
// positions and chains each root has alone.
func TestCompileRoots(t *testing.T) {
	files := map[string]string{
		"guard.sigil": "policy guard: Test@1\nparam floor: duration = 1h\nwhen release.soak < floor {\n  deny(reason: soak_too_short)\n}",
		"z.sigil":     "policy z.team: Test@1\nuse guard\nguard()\nwhen true {\n  review(reason: a, approvers: [\"z\"])\n}\nassert(\"z_named\", actor.name != \"\")",
		"a.sigil":     "policy a.team: Test@1\nparam who: string\nwhen release.hotfix {\n  review(reason: a, approvers: [who])\n}\nassert(\"a_named\", actor.name != \"\")",
		"gated.sigil": "policy gated: Test@1\nuse guard\nwhen release.hotfix {\n  guard(floor: 2h)\n}",
	}
	order := []string{"guard.sigil", "z.sigil", "a.sigil", "gated.sigil"}
	who := map[string]eval.Value{"who": reflect.ValueOf("ada")}
	tests := []struct {
		name    string
		roots   []string
		params  map[string]map[string]eval.Value // by root
		static  bool
		collect bool
		input   func(Input) Input
		want    string   // describe(out)
		failed  []string // the reasons of the failing asserts, in order
		err     string
		help    string
	}{
		{
			name: "candidates of equal rank come in root order, then position", roots: []string{"a.team", "z.team"}, params: map[string]map[string]eval.Value{"a.team": who}, collect: true,
			input: func(in Input) Input { in.Release.Hotfix = true; in.Release.Soak = 0; return in },
			want:  "deny soak_too_short 4:3 [release.soak < 1h] *\nreview a 4:3 [release.hotfix] *\nreview a 5:3 [true] *",
		},
		{
			name: "the order of the roots given decides, not their names", roots: []string{"z.team", "a.team"}, params: map[string]map[string]eval.Value{"a.team": who}, collect: true,
			input: func(in Input) Input { in.Release.Hotfix = true; return in },
			want:  "review a 5:3 [true] *\nreview a 4:3 [release.hotfix] *",
		},
		{
			name: "failing asserts come in root order", roots: []string{"a.team", "z.team"}, params: map[string]map[string]eval.Value{"a.team": who}, collect: true,
			input:  func(in Input) Input { in.Actor.Name = ""; return in },
			failed: []string{"a_named", "z_named"},
		},
		{
			name: "a ranked kind picks one winner among the roots", roots: []string{"a.team", "z.team"}, params: map[string]map[string]eval.Value{"a.team": who},
			input: func(in Input) Input { in.Release.Soak = 0; return in },
			want:  "deny soak_too_short 4:3 [release.soak < 1h] *\nreview a 5:3 [true]",
		},
		{
			name: "a root's param without a value", roots: []string{"a.team", "z.team"},
			err:  "a.sigil:2:1: param `who` of root a.team has no value",
			help: `every policy no other policy invokes is a root, compiled with no arguments; give the param a default, bind it with policy.Params{"who": ...}, or invoke a.team from another policy`,
		},
		{name: "a static compile leaves a root's param unbound", roots: []string{"a.team", "z.team"}, static: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k, b, errs := gokind.Build(testOptions(tt.collect))
			if errs != nil {
				t.Fatal(errs)
			}
			srcs := checkAll(t, k, order, files)
			roots := make([]eval.Root, len(tt.roots))
			for i, name := range tt.roots {
				roots[i] = eval.Root{Source: srcs[name], Params: tt.params[name]}
			}
			p, err := eval.CompileRoots("roots:Test", roots, k, b, srcs, eval.Options{Static: tt.static})
			if tt.err != "" {
				if err == nil || err.Error() != tt.err || err.Help != tt.help {
					t.Fatalf("CompileRoots() error = %v (%v), want %q (%s)", err, err, tt.err, tt.help)
				}
				return
			}
			if err != nil {
				t.Fatalf("CompileRoots: %v (%s)", err, err.Help)
			}
			if p.Name != "roots:Test" || !p.Union() || !slices.Equal(p.Roots, tt.roots) {
				t.Errorf("the union is %s of %v, want roots:Test of %v", p.Name, p.Roots, tt.roots)
			}
			if tt.static {
				return
			}
			in := input
			if tt.input != nil {
				in = tt.input(in)
			}
			out, rerr := p.Eval(&in)
			if rerr != nil {
				t.Fatalf("Eval: %v", rerr)
			}
			if got := describe(out); got != tt.want {
				t.Errorf("candidates:\n%s\nwant:\n%s", got, tt.want)
			}
			var failed []string
			for _, f := range out.Failed {
				failed = append(failed, f.Assert.Reason)
			}
			if !slices.Equal(failed, tt.failed) {
				t.Errorf("failing asserts = %v, want %v", failed, tt.failed)
			}
			for _, c := range out.Candidates {
				if c.Reason == "soak_too_short" && (len(c.Chain) != 1 || c.Chain[0].Policy != "z.team") {
					t.Errorf("the guard's candidate has the chain %+v, want the one invocation in z.team", c.Chain)
				}
				if c.Reason == "a" && len(c.Chain) != 0 {
					t.Errorf("a root's own candidate has the chain %+v, want none", c.Chain)
				}
			}
		})
	}
}

// TestRootsRequirement checks how a union reaches a policy: a root is
// reached unconditionally, as are the policies a root invokes at its top
// level, and a policy invoked only under a `when` is gated.
func TestRootsRequirement(t *testing.T) {
	files := map[string]string{
		"guard.sigil": "policy guard: Test@1\nwhen release.soak < 1h {\n  deny(reason: soak_too_short)\n}",
		"audit.sigil": "policy audit: Test@1\nwhen false {\n  deny(reason: a)\n}",
		"top.sigil":   "policy top: Test@1\nuse guard\nguard()",
		"gated.sigil": "policy gated: Test@1\nuse audit\nwhen release.hotfix {\n  audit()\n}",
	}
	k, b, errs := gokind.Build(testOptions(false))
	if errs != nil {
		t.Fatal(errs)
	}
	srcs := checkAll(t, k, []string{"guard.sigil", "audit.sigil", "top.sigil", "gated.sigil"}, files)
	p, err := eval.CompileRoots("roots:Test", []eval.Root{{Source: srcs["gated"]}, {Source: srcs["top"]}}, k, b, srcs, eval.Options{})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		policy        string
		invoked       bool
		unconditional bool
		gated         int
	}{
		{policy: "top", invoked: true, unconditional: true},
		{policy: "guard", invoked: true, unconditional: true},
		{policy: "audit", invoked: true, gated: 1},
		{policy: "nope"},
	}
	for _, tt := range tests {
		req := p.Requirement(tt.policy)
		if req.Invoked != tt.invoked || req.Unconditional != tt.unconditional || len(req.Gated) != tt.gated {
			t.Errorf("Requirement(%s) = %+v, want invoked %v, unconditional %v and %d gated", tt.policy, req, tt.invoked, tt.unconditional, tt.gated)
		}
	}
	if got := strings.Join(p.Instances(), " "); got != "gated audit top guard" {
		t.Errorf("Instances() = %s, want the roots and what they use, and no document for the union", got)
	}
}
