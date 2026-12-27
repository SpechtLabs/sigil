package policy

import (
	"slices"

	"github.com/spechtlabs/sigil/internal/eval"
)

// Policy is a compiled policy of the kind with input type In, from
// [Kind.Load], [Kind.LoadRoots] or [Kind.Compile]. It is immutable and safe to evaluate from
// any number of goroutines at once, so replacing one at run time is a
// pointer swap, for example through a [sync/atomic.Pointer].
type Policy[In any] struct {
	kind *Kind[In]
	prog *eval.Policy
	name string
}

// Name returns the name of the root policy, as its header declares it,
// for example "payments.production". A policy from [Kind.LoadRoots] has
// several roots and no document of its own; its name is "roots:"
// followed by the kind's name, for example "roots:DeployApproval", which
// no document can have.
func (p *Policy[In]) Name() string { return p.name }

// Roots returns the names of the policy's roots, sorted: the one root
// [Kind.Load] or [Kind.Compile] was given, or every root [Kind.LoadRoots]
// found. A host that reloads logs them to show which policies take part.
func (p *Policy[In]) Roots() []string { return slices.Clone(p.prog.Roots) }
