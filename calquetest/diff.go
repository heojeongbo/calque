package calquetest

import (
	"strconv"
	"strings"
)

// FirstDiff names the first line where two texts disagree, with both spellings
// and tabs made visible.
//
// It answers with one line rather than a full diff because that is what a
// byte-identity failure needs: the reference and golden tests compare whole
// generated files, and the first divergent line is where the reading starts.
func FirstDiff(want, got string) string {
	lw, lg := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(lw) && i < len(lg); i++ {
		if lw[i] != lg[i] {
			return "line " + strconv.Itoa(i+1) +
				"\n  want: " + visible(lw[i]) +
				"\n  got:  " + visible(lg[i])
		}
	}
	if len(lw) != len(lg) {
		return "line count " + strconv.Itoa(len(lw)) + " vs " + strconv.Itoa(len(lg))
	}
	return "(no line differs)"
}

func visible(s string) string { return "\"" + strings.ReplaceAll(s, "\t", "\\t") + "\"" }
