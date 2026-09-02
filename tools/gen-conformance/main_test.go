package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestGeneratedIsCurrent pins the committed tree to what this tool produces.
//
// The suite that runs it proves what generated code *does*; this proves the
// code it runs is the code calque emits today. Without it the two drift and
// the suite goes on passing against an emitter nobody ships -- which is the
// same failure the goldens exist to catch, one layer out.
//
// Run `go run ./tools/gen-conformance` and commit the result.
func TestGeneratedIsCurrent(t *testing.T) {
	// The tool writes relative to the repository root, and so does this.
	require.NoError(t, os.Chdir("../.."))

	if _, err := os.Stat(esPlugin); err != nil {
		// A skip is honest on a developer's cold machine and a lie in CI: this
		// is the one Go test that reaches across the language boundary, and a
		// checkout where nobody has run `cd ts && pnpm install` has no
		// protoc-gen-es to reach. CI installs the workspace before the suite,
		// so a missing plugin there means the install broke, not that there is
		// nothing to check.
		if os.Getenv("CI") != "" {
			t.Fatalf("%s is missing; CI installs the ts workspace before the suite, so the drift guard would silently not run", esPlugin)
		}
		t.Skipf("%s is missing; run `cd ts && pnpm install`", esPlugin)
	}

	want, err := Generate(t.Context())
	require.NoError(t, err)

	got := map[string][]byte{}
	err = filepath.Walk(Root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		body, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		rel, _ := filepath.Rel(Root, path)
		got[filepath.ToSlash(rel)] = body
		return nil
	})
	require.NoError(t, err, "the generated tree is missing; run `go run ./tools/gen-conformance`")

	for name, body := range want {
		have, ok := got[name]
		require.True(t, ok, "%s is not committed; run `go run ./tools/gen-conformance`", name)
		require.Equal(t, string(body), string(have),
			"%s is stale; run `go run ./tools/gen-conformance`", name)
		delete(got, name)
	}
	for name := range got {
		t.Errorf("%s is committed and no longer generated; run `go run ./tools/gen-conformance`", name)
	}
}
