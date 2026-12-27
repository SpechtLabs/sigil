package lsp

import (
	"slices"
	"strings"
	"testing"
)

// routingKind is a kind whose decisions take reasons that policies
// declare: route next to the two it declares, block with none of its own.
const routingKind = `kind Routing version 1

input model: string
input tenant: string

decision block {
  reason: any
}

decision route {
  reason: pinned | no_rule_matched | any
  target: string = "default"
}

collect one
precedence block > route
precedence route: pinned > no_rule_matched

default route(reason: no_rule_matched)
`

// routingHead starts the policy the open reason tests write. Its two
// rules declare a reason each, which later constructors can reuse.
const routingHead = `policy routes: Routing@1

when tenant == "bank" {
  route(reason: must_not_be_stored, target: "bedrock")
}

when tenant == "sandbox" {
  block(reason: sandbox_has_no_models)
}

`

// routingView loads a workspace of the routing kind and one policy, src,
// whose marker is the cursor, and returns a view of the policy and the
// cursor's offset.
func routingView(t testing.TB, src string) (*view, int) {
	t.Helper()
	offset := strings.Index(src, marker)
	if offset < 0 {
		offset = len(src)
	}
	clean := []byte(strings.Replace(src, marker, "", 1))
	name := root + "/routes.sigil"
	l := &memLoader{files: map[string][]byte{root + "/routing.sigil": []byte(routingKind)}}
	snap := l.Load(root, map[string][]byte{name: clean})
	return newView(snap.Project, name, clean), offset
}

// TestCompleteOpenReasons completes the reason of an open decision: the
// reasons it declares, then the ones the file already gives it, and
// never the one being typed or a reason of another decision.
func TestCompleteOpenReasons(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{name: "declared reasons, then the file's own", src: "when true {\n  route(reason: <|>)\n}", want: []string{"no_rule_matched", "pinned", "must_not_be_stored"}},
		{name: "a decision that declares none", src: "when true {\n  block(reason: <|>)\n}", want: []string{"sandbox_has_no_models"}},
		{name: "a reason being typed isn't offered back", src: "when true {\n  route(reason: must<|>)\n}", want: []string{"must_not_be_stored"}},
		{name: "a new reason has nothing to offer", src: "when true {\n  block(reason: froz<|>)\n}"},
		{name: "reasons of candidates", src: "assert(\"x\", outcome.route.<|>", want: []string{"must_not_be_stored", "no_rule_matched", "pinned"}},
		{name: "reasons of a decision value", src: "assert(\"x\", block.<|>", want: []string{"sandbox_has_no_models"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, offset := routingView(t, routingHead+tt.src)
			items, _, _ := v.complete(offset)
			var got []string
			for _, it := range items {
				got = append(got, it.label)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("completions = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestCompleteOpenDetails checks what the completions of an open
// decision say and insert.
func TestCompleteOpenDetails(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		label   string
		detail  string
		snippet string
	}{
		{name: "a constructor with declared reasons", src: "when true {\n  <|>", label: "route",
			detail: "route takes reason: pinned | no_rule_matched | any, and target: string = \"default\"", snippet: "route(reason: ${1:pinned})"},
		{name: "a constructor without declared reasons", src: "when true {\n  <|>", label: "block",
			detail: "block takes reason: any", snippet: "block(reason: ${1:reason})"},
		{name: "the reason key", src: "when true {\n  route(<|>", label: "reason", detail: "reason: pinned | no_rule_matched | any"},
		{name: "a declared reason", src: "when true {\n  route(reason: <|>", label: "pinned", detail: "reason of route"},
		{name: "a reason of the file's own", src: "when true {\n  route(reason: <|>", label: "must_not_be_stored", detail: "reason of route, used in this file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, offset := routingView(t, routingHead+tt.src)
			items, _, _ := v.complete(offset)
			i := slices.IndexFunc(items, func(it item) bool { return it.label == tt.label })
			if i < 0 {
				t.Fatalf("didn't offer %q", tt.label)
			}
			if items[i].detail != tt.detail {
				t.Errorf("detail = %q, want %q", items[i].detail, tt.detail)
			}
			if items[i].snippet != tt.snippet {
				t.Errorf("snippet = %q, want %q", items[i].snippet, tt.snippet)
			}
		})
	}
}

// TestTargetOpenReasons hovers over the reasons of an open decision. One
// the kind declares goes to its declaration; one the policy declares
// goes to the `any` that lets it.
func TestTargetOpenReasons(t *testing.T) {
	const src = routingHead + `when model == "legacy" {
  route(reason: pinned, target: "azure")
}

assert("stored", route.must_not_be_stored not in outcome or tenant == "bank")
assert("blocked", not (any b in outcome.block.sandbox_has_no_models: tenant != "sandbox"))
`
	tests := []struct {
		at    string // the text before the marker, which src holds once
		hover []string
		def   string
	}{
		{at: "route(reason: must_not", hover: []string{"`must_not_be_stored`, a reason of `route` that policies declare: the kind leaves the list open with `any`.", "reason: pinned | no_rule_matched | any"}, def: "routing.sigil:11:38"},
		{at: "block(reason: sandbox", hover: []string{"`sandbox_has_no_models`, a reason of `block` that policies declare"}, def: "routing.sigil:7:11"},
		{at: "reason: pinned", hover: []string{"`pinned`, a reason of `route`."}, def: "routing.sigil:11:11"},
		{at: "route.must_not", hover: []string{"`must_not_be_stored`, a reason of `route` that policies declare"}, def: "routing.sigil:11:38"},
		{at: "outcome.block.sandbox", hover: []string{"`sandbox_has_no_models`, a reason of `block` that policies declare"}, def: "routing.sigil:7:11"},
		{at: "  block(reason", hover: []string{"reason: any", "The reason of `block`."}, def: "routing.sigil:7:3"},
	}
	for _, tt := range tests {
		t.Run(tt.at, func(t *testing.T) {
			if strings.Count(src, tt.at) != 1 {
				t.Fatalf("the policy holds %q %d times", tt.at, strings.Count(src, tt.at))
			}
			at := strings.Index(src, tt.at) + len(tt.at)
			v, offset := routingView(t, src[:at]+marker+src[at:])
			got := v.targetAt(offset)
			if got == nil {
				t.Fatal("no target")
			}
			for _, want := range tt.hover {
				if !strings.Contains(got.hover, want) {
					t.Errorf("hover = %q, want it to hold %q", got.hover, want)
				}
			}
			if def := where(v, got.defs); def != tt.def {
				t.Errorf("definition = %q, want %q", def, tt.def)
			}
		})
	}
}

// TestSignatureOpenReasons checks the signature of an open decision's
// constructor: the reason list with `any`, and what it says a policy
// may write.
func TestSignatureOpenReasons(t *testing.T) {
	tests := []struct {
		name   string
		src    string
		label  string
		active string
		doc    string
	}{
		{name: "declared reasons and any", src: "when true {\n  route(<|>", label: "route(reason: pinned | no_rule_matched | any, target: string = \"default\")",
			active: "reason: pinned | no_rule_matched | any", doc: "The reason: one of the decision's, pinned, no_rule_matched, or any name that says why this rule exists."},
		{name: "any alone", src: "when true {\n  block(reason: <|>", label: "block(reason: any)",
			active: "reason: any", doc: "The reason: any name that says why this rule exists."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, offset := routingView(t, routingHead+tt.src)
			sig := v.signatureAt(offset)
			if sig == nil {
				t.Fatalf("no signature, want %q", tt.label)
			}
			if sig.label != tt.label {
				t.Errorf("label = %q, want %q", sig.label, tt.label)
			}
			active, doc := "", ""
			if sig.active >= 0 && sig.active < len(sig.params) {
				p := sig.params[sig.active]
				active, doc = sig.label[p.from:p.to], p.doc
			}
			if active != tt.active {
				t.Errorf("active parameter = %q, want %q", active, tt.active)
			}
			if doc != tt.doc {
				t.Errorf("documentation = %q, want %q", doc, tt.doc)
			}
		})
	}
}
