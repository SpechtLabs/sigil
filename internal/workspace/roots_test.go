package workspace

import (
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/sigil/internal/bundle"
)

// otherKind is a second kind for the projects of several kinds.
const otherKind = "kind Other version 1\n\ninput s: string\n\ndecision grant {\n  reason: yes\n}\n\ncollect all\n"

// TestUnionOf loads a project of two kinds that share a module without a
// kind, and checks the roots of each kind and what a check of them
// covers.
func TestUnionOf(t *testing.T) {
	files := []File{
		{Name: "/r/k.sigil", Source: []byte(lookupKind)},
		{Name: "/r/other.sigil", Source: []byte(otherKind)},
		{Name: "/r/names.sigil", Source: []byte("module names\n\npub let limit = 3\npub let word = \"x\"\n")},
		{Name: "/r/k/guard.sigil", Source: []byte("policy k.guard: K@1\n\nuse names.{limit}\n\nwhen n > limit {\n  deny(reason: no)\n}\n")},
		{Name: "/r/k/main.sigil", Source: []byte("policy k.main: K@1\n\nuse k.helper\n\nwhen n < 0 {\n  helper()\n}\n---\npolicy k.helper: K@1\n\nwhen n == 0 {\n  deny(reason: no)\n}\n")},
		{Name: "/r/k/unused.sigil", Source: []byte("module k.unused: K@1\n\npub let broken = m > 1\n")},
		{Name: "/r/other/main.sigil", Source: []byte("policy other.main: Other@1\n\nuse names.{word}\n\nwhen s == wrod {\n  grant(reason: yes)\n}\n")},
	}
	trusted := []File{{Name: "/t/g.sigil", Source: []byte("policy k.trusted: K@1\n")}}
	p := NewLoader(nil).Load(files, trusted)
	p.Check()

	if !p.shared["names"] || p.Shared() == nil || p.Shared().Kind.Model.Name != "K" {
		t.Errorf("the module without a kind isn't shared by the first group: %v, %v", p.shared, p.Shared())
	}
	for _, g := range p.Groups() {
		if d := g.Bundle.Document("names"); d == nil || !d.Kindless() {
			t.Errorf("the %s group doesn't hold the module without a kind", g.Kind.Model.Name)
		}
	}

	u, err := p.UnionOf("K")
	if err != nil {
		t.Fatal(err)
	}
	if u.Name() != "roots:K" || !slices.Equal(u.Policies, []string{"k.guard", "k.main", "k.helper"}) {
		t.Errorf("the union is %s of the policies %v", u.Name(), u.Policies)
	}
	if got := u.Bundle().Roots(); !slices.Equal(got, []string{"k.guard", "k.main"}) {
		t.Errorf("the roots are %v, want k.guard and k.main: an invoked policy and a trusted one aren't roots", got)
	}
	if errs := u.Scope.Keep(p.Errors()); errs != nil {
		t.Errorf("the scope of K's roots keeps %v, want nothing: the unused module and the other kind are outside it", errs)
	}
	prog, errs := u.Compile(bundle.Options{Static: true})
	if errs != nil || !slices.Equal(prog.Roots, []string{"k.guard", "k.main"}) {
		t.Errorf("Compile() = %v, %v", prog, errs)
	}

	other, err := p.UnionOf("Other")
	if err != nil {
		t.Fatal(err)
	}
	if errs := other.Scope.Keep(p.Errors()); len(errs) != 1 || errs[0].Msg != "unknown name `wrod`" {
		t.Errorf("the scope of Other's roots keeps %v, want the one error in its policy", errs)
	}

	_, err = p.UnionOf("Othr")
	if err == nil || err.Error() != "no policy is written against kind Othr" || !strings.Contains(strings.Join(err.Advice(), "\n"), `did you mean "Other"? the bundle's policies are written against: K, Other`) {
		t.Errorf("UnionOf(Othr) = %v, %v", err, err.Advice())
	}
	if !p.WrittenAgainst("Other") || p.WrittenAgainst("Othr") {
		t.Error("WrittenAgainst doesn't tell a kind the headers name from one they don't")
	}

	diags, err := p.Diagnose(Checks{Roots: []string{"K"}})
	if err != nil || diags != nil {
		t.Errorf("Diagnose of K's roots = %v, %v, want nothing", diags, err)
	}
	diags, err = p.Diagnose(Checks{})
	if err != nil || len(diags) != 2 {
		t.Errorf("Diagnose of everything = %v, %v, want the unused module's error and the other kind's", diags, err)
	}
}

// TestKindlessAlone loads modules without a kind and no document of a
// kind: they're still checked, in a group of their own.
func TestKindlessAlone(t *testing.T) {
	p := NewLoader(nil).Load([]File{
		{Name: "/r/names.sigil", Source: []byte("module names\n\nuse limits.{max}\n\npub let limit = max\npub let bad = n > 1\n")},
		{Name: "/r/limits.sigil", Source: []byte("module limits\n\npub let max = 3\n")},
	}, nil)
	p.Check()
	if len(p.Groups()) != 0 || p.Shared() == nil {
		t.Fatalf("Groups() = %v and Shared() = %v, want no kind's group and one for the modules", p.Groups(), p.Shared())
	}
	errs := p.Errors()
	if len(errs) != 1 || errs[0].Msg != "unknown name `n`" || errs[0].File != "/r/names.sigil" {
		t.Errorf("Errors() = %v, want the one unknown name", errs)
	}
	if _, err := p.UnionOf("K"); err == nil || !strings.Contains(strings.Join(err.Advice(), "\n"), "the bundle defines no policies") {
		t.Errorf("UnionOf(K) = %v", err)
	}
}
