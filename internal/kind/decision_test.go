package kind_test

import (
	"testing"

	"github.com/spechtlabs/sigil/internal/kind"
	"github.com/spechtlabs/sigil/internal/types"
)

func TestDecisionSignature(t *testing.T) {
	k := deploy()
	tests := []struct {
		got, want string
	}{
		{k.Decision("deny").Signature(), "deny takes reason: not_eligible | soak_too_short | no_rule_matched"},
		{k.Decision("review").Signature(), "review takes reason: service_owner | everyone, and approvers: list<string>"},
		{k.Decision("approve").Signature(), "approve takes reason: release_manager | payments_sre | open, and bake: duration = 1h"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("Signature() = %q, want %q", tt.got, tt.want)
		}
	}
}

func TestDecisionSignatureWithSeveralFields(t *testing.T) {
	d := deploy().Decision("review")
	d.Fields = append(d.Fields, &kind.Field{Name: "ticket", Type: types.String})
	want := "review takes reason: service_owner | everyone, approvers: list<string>, and ticket: string"
	if got := d.Signature(); got != want {
		t.Errorf("Signature() = %q, want %q", got, want)
	}
}

// An open decision takes its declared reasons and any other plain
// identifier; a closed one only what it declares.
func TestOpenDecision(t *testing.T) {
	closed := &kind.Decision{Name: "deny", Reasons: []string{"banned", "no_rule_matched"}, Ranked: []string{"banned", "no_rule_matched"}}
	open := &kind.Decision{Name: "route", Reasons: []string{"pinned", "no_rule_matched"}, Ranked: []string{"pinned", "no_rule_matched"}, Open: true,
		Fields: []*kind.Field{{Name: "target", Type: types.String}}}
	bare := &kind.Decision{Name: "note", Open: true}

	takes := []struct {
		d      *kind.Decision
		reason string
		has    bool
		takes  bool
		rank   int
	}{
		{closed, "banned", true, true, 0},
		{closed, "no_rule_matched", true, true, 1},
		{closed, "fill_quota", false, false, 0},
		{open, "pinned", true, true, 0},
		{open, "no_rule_matched", true, true, 1},
		{open, "fill_quota", false, true, 2},
		{open, "must_not_be_stored", false, true, 2},
		{open, "any", false, false, 2},
		{open, "when", false, false, 2},
		{open, "not-a-name", false, false, 2},
		{open, "", false, false, 2},
		{bare, "fill_quota", false, true, 0},
		{bare, "must_not_be_stored", false, true, 0},
	}
	for _, tt := range takes {
		if got := tt.d.HasReason(tt.reason); got != tt.has {
			t.Errorf("%s.HasReason(%q) = %v, want %v", tt.d.Name, tt.reason, got, tt.has)
		}
		if got := tt.d.TakesReason(tt.reason); got != tt.takes {
			t.Errorf("%s.TakesReason(%q) = %v, want %v", tt.d.Name, tt.reason, got, tt.takes)
		}
		if got := tt.d.ReasonRank(tt.reason); got != tt.rank {
			t.Errorf("%s.ReasonRank(%q) = %d, want %d", tt.d.Name, tt.reason, got, tt.rank)
		}
	}

	texts := []struct {
		got, want string
	}{
		{closed.ReasonList(), "banned | no_rule_matched"},
		{open.ReasonList(), "pinned | no_rule_matched | any"},
		{bare.ReasonList(), "any"},
		{closed.Declares(), "deny declares: banned, no_rule_matched"},
		{open.Declares(), "route declares: pinned, no_rule_matched, and takes any other reason"},
		{bare.Declares(), "note takes any reason"},
		{closed.Undeclared("fill_quota"), "deny declares: banned, no_rule_matched"},
		{open.Undeclared("fill_quota"), "a kind names only the reasons it declares; declare it, like `reason: pinned | no_rule_matched | fill_quota | any`"},
		{bare.Undeclared("fill_quota"), "a kind names only the reasons it declares; declare it, like `reason: fill_quota | any`"},
		{bare.Undeclared("not-a-name"), "a kind names only the reasons it declares; declare it, like `reason: any`"},
		{open.Signature(), "route takes reason: pinned | no_rule_matched | any, and target: string"},
		{bare.Signature(), "note takes reason: any"},
		{open.Source(), "decision route {\n  reason: pinned | no_rule_matched | any\n  target: string\n}\n"},
		{bare.Source(), "decision note {\n  reason: any\n}\n"},
	}
	for _, tt := range texts {
		if tt.got != tt.want {
			t.Errorf("got %q, want %q", tt.got, tt.want)
		}
	}
	if got := len(open.Reasons); got != 2 {
		t.Errorf("rendering the list changed the declared reasons: %v", open.Reasons)
	}
}
