package bundle_test

import (
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/spechtlabs/sigil/internal/bundle"
	"github.com/spechtlabs/sigil/internal/check"
	"github.com/spechtlabs/sigil/internal/lint"
)

func FuzzBundle(f *testing.F) {
	k, errs := check.LoadKind("kind.sigil", []byte(kindSrc))
	if errs != nil {
		f.Fatal(errs)
	}
	for _, src := range []string{library, library + broken, "policy good: K@1\nallow(reason: ok)", "policy good: K@1\nwhen true { allow(ok) }", "policy good: K@1\nuse other\nother()\n---\npolicy other: K@1\nuse good\ngood()", kindSrc} {
		f.Add(src, "good")
	}
	f.Add(kindSrc, "K")
	// Documents of another kind, and modules without a kind.
	f.Add("module names\npub let ok = true\n---\npolicy good: K@1\nuse names.{ok}\nwhen ok { allow(reason: ok) }\n---\npolicy other: Other@1\nuse names\nwhen { }", "good")
	f.Add("module names\nuse lib\npub let a = user\n---\nmodule lib: K@1\n---\npolicy good: K@1\nuse names\n---\npolicy good: Other@1", "names")
	f.Fuzz(func(t *testing.T, src, root string) {
		b := bundle.New(k)
		b.Add("fuzz.sigil", []byte(src))
		_, errs := b.Compile(root, bundle.Options{Static: true})
		first := b.Render(errs)
		_, again := b.Compile(root, bundle.Options{Static: true})
		if first != b.Render(again) {
			t.Fatal("compiling twice changed diagnostics")
		}
		a := lint.Run(b, lint.Options{Kind: k})
		if !reflect.DeepEqual(a, lint.Run(b, lint.Options{Kind: k})) { //nolint:govet // deepequalerrors: diagnostics compare field by field, and a lint finding has no Cause
			t.Fatal("linting is not deterministic")
		}
		loaded := bundle.New(k)
		if err := loaded.Load(fstest.MapFS{"fuzz.sigil": &fstest.MapFile{Data: []byte(src)}}); err != nil {
			t.Fatal(err)
		}
		_, fromFS := loaded.Compile(root, bundle.Options{Static: true})
		if first != loaded.Render(fromFS) {
			t.Fatal("filesystem and source compilation disagree")
		}
		// The union of the roots compiles when every policy does, and
		// each root of a union that compiles does so alone.
		names := loaded.Roots()
		roots := make([]bundle.Root, len(names))
		for i, name := range names {
			roots[i] = bundle.Root{Name: name}
		}
		union, uerrs := loaded.CompileRoots(roots, bundle.Options{Static: true})
		if union == nil {
			return
		}
		if uerrs != nil || !reflect.DeepEqual(union.Roots, names) {
			t.Fatalf("the union has roots %v and errors %v, want %v and none", union.Roots, uerrs, names)
		}
		for _, name := range names {
			if _, errs := loaded.Compile(name, bundle.Options{Static: true}); errs != nil {
				t.Fatalf("the union compiles, and its root %s doesn't: %s", name, loaded.Render(errs))
			}
		}
	})
}
