package cmd

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Two pages enumerate the registry in prose. Both are read here.
//
// Internal because the check has to compose the line `calque targets` would
// print, and accepts is what decides the half of it that is not a name.
const (
	docsCLI    = "../docs/cli.md"
	docsConfig = "../docs/configuration.md"
)

// TestDocsListTheRegistry holds every page that enumerates the composition to
// the composition.
//
// `calque targets` exists because the registry is a compile-time fact with no
// other observable form, and these pages reproduce its answer so that a reader
// does not have to run it. A reproduction nothing checks is the same shape as
// an index nobody regenerates: swift and grdb were registered in registry.go
// and named in neither page, so for a week the documented build and the shipped
// build were different builds and every page said otherwise.
//
// It composes what the command would print rather than searching for names.
// "go" and "ts" occur in prose on both pages, so a substring search would pass
// on a page that had gone entirely quiet.
func TestDocsListTheRegistry(t *testing.T) {
	r := Registry()
	require.NoError(t, r.Err())

	t.Run("cli.md reproduces `calque targets`", func(t *testing.T) {
		var want []string
		for _, name := range r.TargetNames() {
			target, err := r.LookupTarget(name)
			require.NoError(t, err)
			want = append(want, fmt.Sprintf("target   %-9s %s", name, accepts(target)))
		}
		for _, name := range r.BackendNames() {
			want = append(want, fmt.Sprintf("backend  %s", name))
		}

		got := linesWithPrefix(read(t, docsCLI), "target  ", "backend ")
		require.Equal(t, want, got,
			"%s reproduces what `calque targets` prints, and no longer matches what it would print",
			docsCLI)
	})

	t.Run("configuration.md names every target", func(t *testing.T) {
		rows := tableUnder(t, read(t, docsConfig), "| target | backends it accepts |")

		var named []string
		for _, row := range rows {
			named = append(named, strings.Trim(strings.TrimSpace(row[0]), "`"))
		}
		// A set, not a sequence: which target a reader should meet first is an
		// editorial decision, and the page puts ts there because it is the one
		// most people arrive for. The command's output above is a sequence,
		// because there it is reproducing something ordered.
		require.ElementsMatch(t, r.TargetNames(), named,
			"%s's registered-targets table and the registry have drifted", docsConfig)

		// And each row has to say what that target actually pairs with, so a
		// target that gains a backend cannot leave the table half true.
		for i, row := range rows {
			target, err := r.LookupTarget(named[i])
			require.NoError(t, err)
			for _, backend := range target.Backends() {
				require.Contains(t, row[1], backend,
					"%s says %s accepts%s, which omits %s", docsConfig, named[i], row[1], backend)
			}
		}
	})

	t.Run("configuration.md's sample error lists every section", func(t *testing.T) {
		known := linesWithPrefix(read(t, docsConfig), "\tthis build knows:")
		require.Len(t, known, 1, "%s no longer shows the unclaimed-section error", docsConfig)

		for _, section := range r.Sections() {
			require.Contains(t, known[0], section,
				"%s shows a build that does not know %s", docsConfig, section)
		}
	})
}

func read(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(body)
}

// linesWithPrefix is every line of the page starting with one of the prefixes,
// trimmed of the trailing space a fixed-width column leaves behind.
func linesWithPrefix(page string, prefixes ...string) []string {
	var out []string
	for _, line := range strings.Split(page, "\n") {
		for _, p := range prefixes {
			if strings.HasPrefix(line, p) {
				out = append(out, strings.TrimRight(line, " "))
				break
			}
		}
	}
	return out
}

// tableUnder is the rows beneath a heading. The pages carry several tables, so
// the one wanted is found by saying what it is rather than by its shape.
func tableUnder(t *testing.T, page, heading string) [][]string {
	t.Helper()

	all := strings.Split(page, "\n")
	start := -1
	for i, line := range all {
		if strings.TrimSpace(line) == heading {
			start = i + 2 // the heading, then the |---|---| rule
			break
		}
	}
	require.NotEqual(t, -1, start, "no %q table; this test reads it by that heading", heading)

	var rows [][]string
	for _, line := range all[start:] {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			break
		}
		rows = append(rows, strings.Split(strings.Trim(line, "|"), "|"))
	}
	return rows
}
