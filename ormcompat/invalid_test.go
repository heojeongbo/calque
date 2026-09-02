package ormcompat_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// invalidFixtures pins the message every rejected schema produces.
//
// The corpus is modelled on upstream's examples/graphtest/invalid, for the same
// reason it has one: a validation rule with no broken fixture is a rule nobody
// has watched fail, and the predecessor -- which had no Go tests at all --
// shipped two rules that crashed instead of complaining.
//
// The `want` strings are deliberately fragments of the user-facing text. If a
// message is reworded, this fails, which is the point: the message is the
// feature.
var invalidFixtures = map[string]string{
	"field_and_edge":     `only one of "orm.field" or "orm.edge"`,
	"field_type_message": "a field cannot be a message type",
	"no_key":             "no key is defined",
	"two_keys":           "there can be only one key",
	"key_not_unique":     "the key must be unique",
	"key_nullable":       "the key cannot be nullable",
	"key_not_immutable":  "the key must be immutable",

	"edge_repeated_unique":   "an edge with repeated cardinality cannot be unique",
	"edge_on_scalar":         "an edge must reference a message",
	"edge_target_not_entity": "is not an entity",
	"edge_map":               "a map cannot be an edge",

	"index_no_ref":                     "at least one prop",
	"index_ref_not_found":              "no prop named nope",
	"index_ref_name_mismatch":          "alias is field 4, not 7",
	"index_unnamed":                    "an index must be named",
	"index_includes_erased_non_unique": "includes_erased says nothing about an index that is not unique",

	"version_is_key":   "the version field cannot be the key",
	"version_unique":   "the version field cannot be unique, nullable or immutable",
	"version_not_time": "only the time type supports versioning",
	"version_two":      "there can be only one version field",

	"erased_is_key":       "the erased field cannot be the key",
	"erased_unique":       "the erased field cannot be unique or immutable",
	"erased_and_version":  "the erased field cannot also be the version field",
	"erased_not_time":     "only the time type can say that a row was erased",
	"erased_not_nullable": "being null is how it says the row is still there",
	"erased_two":          "there can be only one erased field",

	"list_filter_not_edge":  "alias is a field, and a filter narrows by an edge",
	"list_filter_renamed":   "owner is field 2, not 7",
	"list_filter_duplicate": "owner is already filters[0]",

	"back_ref_not_found":       "which invalid.T does not have",
	"back_ref_name_mismatch":   "back reference names wrong",
	"back_ref_not_edge":        "a field rather than an edge",
	"back_ref_unique_repeated": "is unique, so this edge cannot be repeated",
}

func TestInvalidSchemasAreRefused(t *testing.T) {
	for name, want := range invalidFixtures {
		t.Run(name, func(t *testing.T) {
			_, err := parse(t, name+".proto")
			require.Error(t, err, "this schema must not be accepted")
			require.Contains(t, err.Error(), want,
				"the message a user reads has changed")
		})
	}
}

// TestEveryRefusalNamesALine holds the diagnostics to naming a place in a file.
//
// A message that says which prop is wrong and not which line to open sends the
// reader searching, and the search is worst in the schema that needs it most:
// the one with thirteen entities across thirteen files. The spans are in the
// request -- calquetest compiles with SourceInfoStandard for this reason, and
// every spec carries its descriptor for this reason -- so a diagnostic without
// a position is a diagnostic that did not ask.
//
// Every fixture, with no exemption list. When one of these cannot name a line
// the honest thing is to find out why rather than to write it down here.
func TestEveryRefusalNamesALine(t *testing.T) {
	// file:line:col, the spelling protoc and buf use.
	position := regexp.MustCompile(`(?m)^[^\s:]+\.proto:\d+:\d+: `)

	for name := range invalidFixtures {
		t.Run(name, func(t *testing.T) {
			_, err := parse(t, name+".proto")
			require.Error(t, err)

			for _, line := range strings.Split(err.Error(), "\n") {
				if strings.HasPrefix(line, "\t") {
					continue // a hint, which hangs off the line above it
				}
				require.Regexp(t, position, line,
					"this refusal names no place in any file, so a reader is told what is wrong and not where")
			}
		})
	}
}

// TestEveryInvalidFixtureIsClaimed keeps the corpus and the table in step.
//
// Without it, adding a fixture and forgetting the table entry leaves a proto in
// the tree that nothing ever compiles -- which reads as coverage and is not.
func TestEveryInvalidFixtureIsClaimed(t *testing.T) {
	entries, err := os.ReadDir("../testdata/proto/invalid")
	require.NoError(t, err)

	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".proto")
		if name == entry.Name() {
			continue
		}
		require.Contains(t, invalidFixtures, name,
			"%s is in the corpus but no test says what it should report",
			filepath.Join("testdata/proto/invalid", entry.Name()))
	}
	require.Len(t, invalidFixtures, len(entries),
		"the table names a fixture that is not in the corpus")
}

// docsTable is the validation table in docs/annotations.md: the row's message,
// which is the column this file's `want` strings are fragments of.
const docsTable = "../docs/annotations.md"

// docsHeading is the row that starts it. The page has other two-column tables,
// so the table is found by what it says it is.
const docsHeading = "| what you wrote | what it says |"

// docsExempt marks a row that documents a rule with no fixture behind it.
//
// There is exactly one, and it is marked in the page as well as here: an
// unknown option field cannot be written in .proto source, because carrying one
// means naming an extension the compiler would reject. The rule is real and
// tested -- vocab_internal_test.go builds the bytes by hand -- so the row
// belongs in the page, and the page marks it so a reader is not sent looking
// for a fixture that cannot exist.
const docsExempt = "†"

// TestDocsTableMatchesFixtures is the third leg.
//
// TestEveryInvalidFixtureIsClaimed holds the corpus and the table above in
// step, and until this test the page was outside that: it claimed in prose that
// "a test asserts that the corpus and the table are the same set", and no test
// read the page at all. It had drifted by three rows -- every list filter
// error, the newest rule in the file -- which is exactly what an unwatched
// claim does.
//
// The page is where a user meets these messages, so a message that reaches a
// user and not the page is the same failure as a rule with no fixture.
func TestDocsTableMatchesFixtures(t *testing.T) {
	page, err := os.ReadFile(docsTable)
	require.NoError(t, err)

	// The page has several two-column tables, so the table is found by its
	// heading rather than by shape, and read until the rows stop.
	lines := strings.Split(string(page), "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == docsHeading {
			start = i + 2 // the heading, then the |---|---| rule
			break
		}
	}
	require.NotEqual(t, -1, start,
		"%s no longer has a %q table; this test reads it by that heading", docsTable, docsHeading)

	// A row is `| what you wrote | `what it says` |`. The second column is the
	// one to match: the first is prose about the annotation.
	type row struct{ wrote, says string }
	var rows []row
	for _, line := range lines[start:] {
		if !strings.HasPrefix(strings.TrimSpace(line), "|") {
			break
		}
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		require.Len(t, cells, 2, "row is not two columns: %s", line)
		rows = append(rows, row{
			strings.TrimSpace(cells[0]),
			strings.Trim(strings.TrimSpace(cells[1]), "`"),
		})
	}
	require.NotEmpty(t, rows, "%s has no validation table; has it moved?", docsTable)

	claimed := map[string]bool{}
	for name, want := range invalidFixtures {
		found := false
		for _, r := range rows {
			if strings.Contains(r.says, want) {
				claimed[r.says] = true
				found = true
				break
			}
		}
		require.True(t, found,
			"%s refuses a schema with %q and %s does not say so;\n"+
				"a message a user reads and the page does not carry have drifted",
			name, want, docsTable)
	}

	for _, r := range rows {
		if claimed[r.says] || strings.Contains(r.wrote, docsExempt) {
			continue
		}
		t.Errorf("%s documents %q and no fixture produces it;\n"+
			"add the fixture, or mark the row %s and say why", docsTable, r.says, docsExempt)
	}
}
