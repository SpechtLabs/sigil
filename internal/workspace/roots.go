package workspace

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/sigil/internal/bundle"
	"github.com/spechtlabs/sigil/internal/diag"
	"github.com/spechtlabs/sigil/internal/eval"
)

// Union is the roots of one kind, which a host loads together with
// policy.Kind.LoadRoots: every policy of the kind that no other policy
// invokes, trusted ones apart.
type Union struct {
	Group    *Group
	Scope    *Scope   // the kind's policies and every document they use
	Policies []string // the kind's policies, trusted ones apart, sorted
}

// UnionOf returns the roots of the kind called name, among the kinds the
// project's policies are written against. The project must have been
// checked.
func (p *Project) UnionOf(name string) (*Union, humane.Error) {
	g := p.groups[name]
	if g == nil || len(g.Bundle.Policies()) == 0 {
		var kinds []string
		for _, other := range p.Groups() {
			if len(other.Bundle.Policies()) > 0 {
				kinds = append(kinds, other.Kind.Model.Name)
			}
		}
		sort.Strings(kinds)
		help := "the bundle defines no policies"
		if len(kinds) > 0 {
			help = "the bundle's policies are written against: " + strings.Join(kinds, ", ")
		}
		if near, ok := diag.Nearest(name, kinds); ok {
			help = fmt.Sprintf("did you mean %q? %s", near, help)
		}
		return nil, humane.New(fmt.Sprintf("no policy is written against kind %s", name), help)
	}
	policies := g.Bundle.Policies()
	return &Union{Group: g, Scope: p.ScopeOf(policies), Policies: policies}, nil
}

// WrittenAgainst reports whether a document's header names the kind
// called name, whether or not the kind was found and checks. A caller
// that finds no roots for a kind some document names reports what's
// wrong with the project rather than the kind as unknown.
func (p *Project) WrittenAgainst(name string) bool {
	for _, d := range p.docs {
		if _, ref, ok := header(d.Node); ok && ref != nil && ref.Name == name {
			return true
		}
	}
	return false
}

// Name returns the name of the union's compiled policy, such as
// "roots:DeployApproval".
func (u *Union) Name() string { return bundle.RootsName(u.Group.Kind.Model.Name) }

// Bundle returns the bundle the union compiles in.
func (u *Union) Bundle() *bundle.Bundle { return u.Scope.Bundle(u.Group) }

// Compile compiles the union as a host's LoadRoots does, with o's
// binding and requirements. No root has a param bound, so outside a
// static compile a root's param without a default is an error.
func (u *Union) Compile(o bundle.Options) (*eval.Policy, diag.ErrorList) {
	b := u.Bundle()
	names := b.Roots()
	roots := make([]bundle.Root, len(names))
	for i, name := range names {
		roots[i] = bundle.Root{Name: name}
	}
	return b.CompileRoots(roots, o)
}
