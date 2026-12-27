package lint

import "testing"

// TestOneEdit checks which pairs of reasons count as one name misspelled.
func TestOneEdit(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"pined", "pinned", true},                         // a letter dropped
		{"pinnned", "pinned", true},                       // a letter added
		{"pinmed", "pinned", true},                        // a letter replaced
		{"pinend", "pinned", true},                        // adjacent letters swapped
		{"Pinned", "pinned", true},                        // case alone
		{"owners", "owner", true},                         // a plural
		{"pinned", "pinned", false},                       // the same name
		{"pind", "pinned", false},                         // two edits
		{"lab", "lib", false},                             // too short to tell
		{"abc", "abcd", false},                            // too short to tell
		{"tier1", "tier2", false},                         // a numbered series
		{"zone_a", "zone_b", false},                       // a lettered series
		{"a_zone", "b_zone", false},                       // a lettered series, in front
		{"zone_a_eu", "zone_b_eu", false},                 // a lettered series, in the middle
		{"zone_ab", "zone_ac", true},                      // the letter isn't a word of its own
		{"tier1", "tier12", true},                         // a digit added isn't a series
		{"fill_bedrok_quota", "fill_bedrock_quota", true}, // the case the lint is for
	}
	for _, tt := range tests {
		if got := oneEdit(tt.a, tt.b); got != tt.want {
			t.Errorf("oneEdit(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
		if got := oneEdit(tt.b, tt.a); got != tt.want {
			t.Errorf("oneEdit(%q, %q) = %v, want %v", tt.b, tt.a, got, tt.want)
		}
	}
}
