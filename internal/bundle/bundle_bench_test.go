package bundle_test

import (
	"fmt"
	"testing"
	"testing/fstest"

	"github.com/spechtlabs/sigil/internal/benchtest"
	"github.com/spechtlabs/sigil/internal/bundle"
)

// BenchmarkBundleRoots compiles the roots of one kind from a tree that
// holds as many documents of three other kinds: parsed once, outside
// the loop, and indexed, checked and compiled in it.
func BenchmarkBundleRoots(b *testing.B) {
	k, binding := benchtest.Kind(b, true)
	for _, n := range []int{1, 16, 64} {
		b.Run(fmt.Sprintf("policies=%d", n), func(b *testing.B) {
			fsys := fstest.MapFS{}
			for name, src := range benchtest.Tree([]string{"Bench", "Other", "Third", "Fourth"}, n, 8) {
				fsys[name] = &fstest.MapFile{Data: []byte(src)}
			}
			parsed, err := bundle.Read(fsys)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				tree := bundle.New(k)
				tree.AddParsed(parsed)
				names := tree.Roots()
				roots := make([]bundle.Root, len(names))
				for i, name := range names {
					roots[i] = bundle.Root{Name: name}
				}
				if _, errs := tree.CompileRoots(roots, bundle.Options{Binding: binding}); errs != nil {
					b.Fatal(tree.Render(errs))
				}
			}
		})
	}
}

func BenchmarkBundleCompile(b *testing.B) {
	k, binding := benchtest.Kind(b, false)
	for _, n := range []int{1, 8, 16, 32, 64, 128, 256, 512} {
		b.Run(fmt.Sprintf("rules=%d", n), func(b *testing.B) {
			src := []byte(benchtest.Policy(n))
			b.ReportAllocs()
			for b.Loop() {
				tree := bundle.New(k)
				tree.Add("bench.sigil", src)
				if _, errs := tree.Compile("main", bundle.Options{Binding: binding}); errs != nil {
					b.Fatal(errs)
				}
			}
		})
	}
}
