package diag

import "strings"

// Nearest returns the candidate an author most likely meant by name, for
// a "did you mean" hint, and false when none is close enough to be a
// plausible typo or when name is itself a candidate. Distance counts
// insertions, deletions, substitutions and adjacent transpositions on the
// lowercased strings, so `teir` for `tier` counts one and `release`
// for `Release` counts nothing; the limit is a third of name's length,
// and at least one. Ties go to the earlier candidate.
//
// It lives here, below every stage, so the checker, constant evaluation,
// the input decoder, the test runner and the CLI's configuration all
// suggest the same name.
func Nearest(name string, candidates []string) (string, bool) {
	limit := max(1, len(name)/3)
	best, bestDist := "", limit+1
	lower := strings.ToLower(name)
	for _, c := range candidates {
		if c == name {
			return "", false // it exists; whatever is wrong, it isn't the spelling
		}
		if d := distance(lower, strings.ToLower(c)); d < bestDist {
			best, bestDist = c, d
		}
	}
	return best, bestDist <= limit
}

// Distance counts the edits between a and b as [Nearest] does: the
// insertions, deletions, substitutions and adjacent transpositions that
// turn one into the other, on the lowercased strings. The similar-reason
// lint reads it, to tell a reason one edit away from another.
func Distance(a, b string) int {
	return distance(strings.ToLower(a), strings.ToLower(b))
}

// distance is the optimal string alignment distance between a and b:
// insertions, deletions, substitutions and adjacent transpositions each
// cost one.
func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}
