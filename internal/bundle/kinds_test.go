package bundle_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spechtlabs/sigil/internal/bundle"
	"github.com/spechtlabs/sigil/internal/check"
	"github.com/spechtlabs/sigil/internal/gokind"
)

// tree is a bundle of two kinds: K's documents, a module without a kind
// that both kinds import, and Other's, which K leaves alone.
var tree = map[string]string{
	"names.sigil": "module names\n\npub let mallory = \"mallory\"\n",
	"k/guard.sigil": `policy guard: K@1

use names.{mallory}

when name == mallory {
  deny(reason: banned)
}
`,
	"k/good.sigil": `policy good: K@1

when name != "" {
  allow(reason: ok)
}
`,
	"other/main.sigil": "policy other.main: Other@1\n\nuse names\n\nwhen nothing {\n",
}

// with returns tree with more files, or with files replaced.
func with(files map[string]string) fstest.MapFS {
	out := fstest.MapFS{}
	for name, src := range tree {
		out[name] = &fstest.MapFile{Data: []byte(src)}
	}
	for name, src := range files {
		out[name] = &fstest.MapFile{Data: []byte(src)}
	}
	return out
}

// TestScopedCompile compiles one root from a bundle of several kinds: the
// root and what it uses must check, and nothing else.
func TestScopedCompile(t *testing.T) {
	k, errs := check.LoadKind("k.sigil", []byte(kindSrc))
	if errs != nil {
		t.Fatal(errs)
	}
	tests := []struct {
		name  string
		files map[string]string
		root  string
		want  []string // each diagnostic as file:line:col: message; nil when the compile succeeds
	}{
		{name: "a document of another kind that doesn't parse", root: "good"},
		{name: "a root that imports a module without a kind", root: "guard"},
		{name: "another root that doesn't check", files: map[string]string{"k/broken.sigil": "policy broken: K@1\n\nwhen nam == \"\" {\n  allow(reason: ok)\n}\n"}, root: "good"},
		{name: "the root doesn't check", files: map[string]string{"k/broken.sigil": "policy broken: K@1\n\nwhen nam == \"\" {\n  allow(reason: ok)\n}\n"}, root: "broken",
			want: []string{"k/broken.sigil:3:6: unknown name `nam`"}},
		{name: "a module the root uses doesn't parse", files: map[string]string{"names.sigil": "module names\n\npub let mallory = \n"}, root: "guard",
			want: []string{"k/guard.sigil:3:12: names has no pub let `mallory`", "k/guard.sigil:5:14: unknown name `mallory`", "names.sigil:4:1: expected an expression, found end of file"}},
		{name: "a module the root doesn't use doesn't parse", files: map[string]string{"names.sigil": "module names\n\npub let mallory = \n"}, root: "good"},
		{name: "a header that doesn't parse", files: map[string]string{"other/more.sigil": "policy other.more: Other@1\n---\nmodule : Other@1\n"}, root: "good",
			want: []string{"other/more.sigil:3:8: expected a name after `module`, found `:`"}},
		{name: "text before the first header", files: map[string]string{"other/more.sigil": "stray\n\npolicy other.more: Other@1\n"}, root: "good",
			want: []string{"other/more.sigil:1:1: expected a document header (`policy`, `module` or `kind`), found `stray`"}},
		{name: "a name the root uses is defined twice", files: map[string]string{"other/names.sigil": "module names: Other@1\n"}, root: "guard",
			want: []string{"other/names.sigil:1:8: module names is defined twice"}},
		{name: "a name the root doesn't use is defined twice", files: map[string]string{"other/names.sigil": "module names: Other@1\n"}, root: "good"},
		{name: "the root's name is defined twice, by another kind", files: map[string]string{"other/good.sigil": "policy good: Other@1\n"}, root: "good",
			want: []string{"other/good.sigil:1:8: policy good is defined twice"}},
		{name: "the root is written against another kind", root: "other.main",
			want: []string{"other/main.sigil:1:20: policy other.main is written against kind Other, not K"}},
		{name: "the root imports a document of another kind", files: map[string]string{"k/good.sigil": "policy good: K@1\n\nuse other.main\n"}, root: "good",
			want: []string{"k/good.sigil:3:5: `other.main` is written against another kind, Other"}},
		{name: "a kind document of the kind that doesn't match", files: map[string]string{"k.sigil": strings.Replace(kindSrc, "input name: string", "input name: int", 1)}, root: "good",
			want: []string{"k.sigil:1:6: kind document K doesn't match the host's kind"}},
		{name: "a kind document of another kind that doesn't check", files: map[string]string{"other.sigil": "kind Other version 1\n\ninput x: nope\n"}, root: "good"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := bundle.New(k)
			if err := b.Load(with(tt.files)); err != nil {
				t.Fatal(err)
			}
			_, errs := b.Compile(tt.root, bundle.Options{Binding: gokind.Synthesize(k)})
			var got []string
			for _, e := range errs {
				got = append(got, e.File+":"+e.Pos.String()+": "+e.Msg)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Compile(%s) reported\n  %s\nwant\n  %s", tt.root, strings.Join(got, "\n  "), strings.Join(tt.want, "\n  "))
			}
			// ErrorsFor counts as the compile does; only the compile adds
			// what's wrong with the root itself, such as its kind.
			if again := b.ErrorsFor(tt.root); len(again) != len(errs) && !strings.Contains(tt.name, "the root is written against") {
				t.Errorf("ErrorsFor(%s) = %v, want the %d diagnostics the compile counted", tt.root, again, len(errs))
			}
		})
	}
}

// TestRoots lists the roots of a kind and compiles their union.
func TestRoots(t *testing.T) {
	k, errs := check.LoadKind("k.sigil", []byte(kindSrc))
	if errs != nil {
		t.Fatal(errs)
	}
	const param = "policy limited: K@1\n\nparam who: string\nparam other: string\n\nwhen name == who {\n  deny(reason: banned)\n}\n"
	tests := []struct {
		name    string
		files   fstest.MapFS
		trusted fstest.MapFS
		params  map[string]string // by root, the value of its param who
		require []string
		roots   []string
		want    []string // each diagnostic's message; nil when the compile succeeds
	}{
		{name: "the policies nothing invokes, sorted", files: with(nil), roots: []string{"good", "guard"}},
		{name: "an invoked policy isn't a root, under a when or not", files: fstest.MapFS{"p.sigil": {Data: []byte(library)}}, roots: []string{"gated", "good"}},
		{name: "a policy only a document of another kind names is a root", files: with(map[string]string{"other/caller.sigil": "policy other.caller: Other@1\n\nuse good\n\ngood()\n"}), roots: []string{"good", "guard"}},
		{name: "a trusted policy isn't a root", files: with(nil), trusted: fstest.MapFS{"t.sigil": {Data: []byte("policy trusted.guard: K@1\n")}}, roots: []string{"good", "guard"}},
		{name: "no policy of the kind", files: fstest.MapFS{"o.sigil": {Data: []byte(tree["other/main.sigil"])}}, want: []string{"bundle has no K policy"}},
		{name: "no documents", files: fstest.MapFS{}, want: []string{"bundle has no K policy"}},
		{name: "a root's params without a value", files: with(map[string]string{"k/limited.sigil": param}), roots: []string{"good", "guard", "limited"},
			want: []string{"param `who` of root limited has no value", "param `other` of root limited has no value"}},
		{name: "a root's param with a value", files: with(map[string]string{"k/limited.sigil": strings.Replace(param, "param other: string\n", "", 1)}), params: map[string]string{"limited": "mallory"}, roots: []string{"good", "guard", "limited"}},
		{name: "a required policy that's a root", files: with(nil), require: []string{"guard"}, roots: []string{"good", "guard"}},
		{name: "a required policy a root invokes", files: fstest.MapFS{"p.sigil": {Data: []byte(library)}}, require: []string{"guard"}, roots: []string{"gated", "good"}},
		{name: "a required policy only invoked under a when", files: fstest.MapFS{"p.sigil": {Data: []byte(strings.Replace(library, "guard()\n\nwhen name != \"\" {", "when name != \"\" {", 1))}}, require: []string{"guard"}, roots: []string{"gated", "good"},
			want: []string{"guard must be invoked unconditionally"}},
		{name: "a required policy only invoked in a match arm", files: fstest.MapFS{"p.sigil": {Data: []byte(strings.Replace(strings.Replace(library, "guard()\n\nwhen name != \"\" {", "when name != \"\" {", 1), "when name == \"x\" {\n  guard()\n}", "match name {\n  \"x\" => guard()\n  _ => {}\n}", 1))}}, require: []string{"guard"}, roots: []string{"gated", "good"},
			want: []string{"guard must be invoked unconditionally"}},
		{name: "a required policy no root invokes", files: with(nil), require: []string{"audit"}, roots: []string{"good", "guard"}, want: []string{"no root of K invokes audit"}},
		{name: "a policy of the kind doesn't check", files: with(map[string]string{"k/broken.sigil": "policy broken: K@1\n\nwhen nam == \"\" {\n  allow(reason: ok)\n}\n"}), roots: []string{"broken", "good", "guard"},
			want: []string{"unknown name `nam`"}},
		{name: "an unused module of the kind doesn't check", files: with(map[string]string{"k/unused.sigil": "module unused: K@1\n\npub let x = nam\n"}), roots: []string{"good", "guard"}},
		{name: "a policy of the kind takes a name another kind has", files: with(map[string]string{"z/main.sigil": "policy other.main: K@1\n"}), roots: []string{"good", "guard"},
			want: []string{"policy other.main is defined twice"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := bundle.New(k)
			if tt.trusted != nil {
				trusted := bundle.New(k)
				if err := trusted.Load(tt.trusted); err != nil {
					t.Fatal(err)
				}
				b.Trust(trusted)
			}
			if err := b.Load(tt.files); err != nil {
				t.Fatal(err)
			}
			names := b.Roots()
			if !slices.Equal(names, tt.roots) {
				t.Errorf("Roots() = %v, want %v", names, tt.roots)
			}
			binding := gokind.Synthesize(k)
			roots := make([]bundle.Root, len(names))
			for i, name := range names {
				roots[i] = bundle.Root{Name: name}
				if who, ok := tt.params[name]; ok {
					roots[i].Params = map[string]reflect.Value{"who": reflect.ValueOf(who)}
				}
			}
			prog, errs := b.CompileRoots(roots, bundle.Options{Binding: binding, Require: tt.require})
			var got []string
			for _, e := range errs {
				got = append(got, e.Msg)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("CompileRoots reported %q, want %q", got, tt.want)
			}
			if tt.want != nil {
				return
			}
			if prog.Name != "roots:K" || !slices.Equal(prog.Roots, names) || !prog.Union() {
				t.Errorf("the union is %s of %v, want roots:K of %v", prog.Name, prog.Roots, names)
			}
		})
	}
}

// TestParsed reads a tree once and indexes it into the bundles of two
// kinds: both see the same files, and each takes its own documents.
func TestParsed(t *testing.T) {
	k, errs := check.LoadKind("k.sigil", []byte(kindSrc))
	if errs != nil {
		t.Fatal(errs)
	}
	other, errs := check.LoadKind("other.sigil", []byte(strings.Replace(kindSrc, "kind K ", "kind Other ", 1)))
	if errs != nil {
		t.Fatal(errs)
	}
	parsed, err := bundle.Read(with(map[string]string{"README.md": "not read", ".hidden.sigil": "not read either", "other/main.sigil": "policy other.main: Other@1\n\nuse names\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Files(); !slices.Equal(got, []string{"k/good.sigil", "k/guard.sigil", "names.sigil", "other/main.sigil"}) {
		t.Errorf("Files() = %v", got)
	}
	if got := string(parsed.Source("names.sigil")); got != tree["names.sigil"] {
		t.Errorf("Source(names.sigil) = %q", got)
	}
	if parsed.Source("README.md") != nil {
		t.Error("Source(README.md) isn't nil")
	}
	headers := make([]string, 0, len(parsed.Headers()))
	for _, h := range parsed.Headers() {
		what := "policy"
		if h.Module {
			what = "module"
		}
		headers = append(headers, what+" "+h.Name+": "+h.Kind+" at "+h.File+":"+h.Pos.String())
	}
	want := []string{"policy good: K at k/good.sigil:1:14", "policy guard: K at k/guard.sigil:1:15", "module names:  at names.sigil:1:8", "policy other.main: Other at other/main.sigil:1:20"}
	if !slices.Equal(headers, want) {
		t.Errorf("Headers() =\n  %s\nwant\n  %s", strings.Join(headers, "\n  "), strings.Join(want, "\n  "))
	}

	for _, tt := range []struct {
		kind     string
		policies []string
		docs     []string
	}{
		{kind: "K", policies: []string{"good", "guard"}, docs: []string{"good", "guard", "names"}},
		{kind: "Other", policies: []string{"other.main"}, docs: []string{"names", "other.main"}},
	} {
		model := k
		if tt.kind == "Other" {
			model = other
		}
		b := bundle.New(model)
		b.AddParsed(parsed)
		b.Check()
		if errs := b.Errors(); errs != nil {
			t.Errorf("%s: %v", tt.kind, errs)
		}
		if got := b.Policies(); !slices.Equal(got, tt.policies) {
			t.Errorf("%s: Policies() = %v, want %v", tt.kind, got, tt.policies)
		}
		docs := make([]string, 0, len(b.Documents()))
		for _, d := range b.Documents() {
			docs = append(docs, d.Name)
		}
		if !slices.Equal(docs, tt.docs) {
			t.Errorf("%s: Documents() = %v, want %v", tt.kind, docs, tt.docs)
		}
		if d := b.Document("names"); d == nil || !d.Kindless() || d.Foreign != "" {
			t.Errorf("%s: names isn't a module without a kind: %+v", tt.kind, d)
		}
	}
	one := bundle.Parse("one.sigil", []byte(tree["k/good.sigil"]))
	if got := one.Files(); !slices.Equal(got, []string{"one.sigil"}) {
		t.Errorf("Parse: Files() = %v", got)
	}
}

// TestOwnErrors checks which diagnostics count for the bundle's kind as a
// whole: those of its own documents and the modules without a kind, and a
// name of theirs that was taken, but nothing inside a document of another
// kind.
func TestOwnErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{name: "another kind's broken document", src: "policy a: K@1\n---\npolicy other.p: Other@1\n\nwhen nope {\n"},
		{name: "an unused module of the kind", src: "policy a: K@1\n---\nmodule m: K@1\n\npub let x = nope\n", want: []string{"unknown name `nope`"}},
		{name: "a module without a kind", src: "policy a: K@1\n---\nmodule names\n\npub let x = nope\n", want: []string{"unknown name `nope`"}},
		{name: "a name another kind took", src: "policy other.p: Other@1\n---\npolicy other.p: K@1\n", want: []string{"policy other.p is defined twice"}},
		{name: "a name two other kinds define", src: "policy a: K@1\n---\npolicy other.p: Other@1\n---\npolicy other.p: Third@1\n\nwhen x {\n  y()\n}\n"},
	}
	k, errs := check.LoadKind("k.sigil", []byte(kindSrc))
	if errs != nil {
		t.Fatal(errs)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := bundle.New(k)
			b.Add("b.sigil", []byte(tt.src))
			b.Check()
			errs := b.OwnErrors()
			got := make([]string, 0, len(errs))
			for _, e := range errs {
				got = append(got, e.Msg)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("OwnErrors() = %q, want %q", got, tt.want)
			}
		})
	}
}
