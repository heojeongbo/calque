package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSourcesAreTheDirectory pins the list above to what is actually vendored.
//
// The list is written out three times -- here, and twice in ormopt/drift_test.go
// -- and the copies cannot be collapsed without the tool importing the package
// it generates, which is a poor thing to depend on when the reason you are
// running it is that that package is wrong.
//
// So this pins the one that matters. Adding a seventh .proto and forgetting the
// tool's list means the file is never generated and nothing else notices: the
// drift tests compare the shapes of what they were told about. Once the tool's
// list is right, TestGeneratedMatchesProto sees a linked file its own list does
// not mention and fails in turn, so the three converge from here.
//
// It is the same check TestEveryInvalidFixtureIsClaimed makes about the invalid
// corpus, for the same reason: a table and a directory that are meant to be the
// same set should not be able to stop being one.
func TestSourcesAreTheDirectory(t *testing.T) {
	const dir = "../../proto/calque/orm"

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	var onDisk []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".proto") {
			continue
		}
		onDisk = append(onDisk, filepath.ToSlash(filepath.Join("calque/orm", e.Name())))
	}

	require.ElementsMatch(t, onDisk, sources,
		"the vendored vocabulary and the list gen-ormopt generates from have diverged;\n"+
			"a .proto that is not in the list produces no Go, silently")
}

// TestGeneratedIsCurrent pins the committed ormopt package to the bytes this
// tool produces.
//
// ormopt/drift_test.go compares shapes -- field numbers, names, kinds -- which
// is what catches a .proto edited without rerunning the tool. It cannot see the
// other direction. protoc-gen-go is pinned by go.mod's tool directive, so a
// bump to google.golang.org/protobuf emits different bytes for the same shapes:
// the vendored package goes stale, every shape still matches, and nothing
// fails. Until this test, nothing in the suite ran the tool at all.
//
// Run `go run ./tools/gen-ormopt` and commit the result.
func TestGeneratedIsCurrent(t *testing.T) {
	// The tool compiles from the repository root, and so does this. Put back
	// afterwards: the test above reads a path relative to this directory, and
	// which of the two runs first is not a thing to depend on.
	wd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir("../.."))
	t.Cleanup(func() { _ = os.Chdir(wd) })

	want, err := Generate(t.Context())
	require.NoError(t, err)

	generated := map[string]bool{}
	for _, f := range want {
		generated[f.Name] = true

		have, readErr := os.ReadFile(filepath.FromSlash(f.Name))
		require.NoError(t, readErr,
			"%s is not committed; run `go run ./tools/gen-ormopt`", f.Name)
		require.Equal(t, string(f.Body), string(have),
			"%s is stale; run `go run ./tools/gen-ormopt`", f.Name)
	}

	// And the other way round: a .pb.go nobody generates any more is as much a
	// change as a byte that moved, and the loop above cannot see it.
	committed, err := filepath.Glob(filepath.Join("ormopt", "*.pb.go"))
	require.NoError(t, err)
	for _, path := range committed {
		name := filepath.ToSlash(path)
		require.True(t, generated[name],
			"%s is committed and no longer generated; run `go run ./tools/gen-ormopt`", name)
	}
}
