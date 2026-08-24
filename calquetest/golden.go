package calquetest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/heojeongbo/calque/gen"
)

// Golden compares every file in out against the tree committed under dir, and
// rewrites the tree instead when UPDATE_GOLDEN is set in the environment.
//
// The protocol is the one calque's own targets are tested with, in one place
// instead of three: each emitted file must match its committed counterpart
// byte for byte, and the two sets of names must be equal -- a golden with no
// emitted file is a file that stopped being produced, which is as much a
// change as a byte that moved.
//
// After UPDATE_GOLDEN, read the diff before committing it. The value of a
// golden is that it notices what you did not mean.
func Golden(t *testing.T, dir string, out *gen.Output) {
	t.Helper()

	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		for _, name := range out.Names() {
			body, _ := out.Body(name)
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, body, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if len(out.Names()) == 0 {
			t.Log("nothing was emitted; any previous goldens were removed")
		} else {
			t.Log("goldens rewritten")
		}
		return
	}

	for _, name := range out.Names() {
		t.Run(name, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatalf("no golden for %s; run with UPDATE_GOLDEN=1", name)
			}
			body, _ := out.Body(name)
			if string(want) != string(body) {
				t.Errorf("%s differs from its golden:\n%s", name, FirstDiff(string(want), string(body)))
			}
		})
	}

	emitted := map[string]bool{}
	for _, name := range out.Names() {
		emitted[name] = true
	}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		name := filepath.ToSlash(rel)
		if !emitted[name] {
			t.Errorf("%s has a golden and was not emitted; the set of emitted files changed", name)
		}
		delete(emitted, name)
		return nil
	})
	switch {
	case os.IsNotExist(err):
		// No goldens committed at all -- a new target's first run. The
		// per-file subtests above already said what to do for everything that
		// was emitted; the one case with nothing else to say is nothing
		// emitted either, which deserves its own sentence rather than a raw
		// lstat error.
		if len(out.Names()) == 0 {
			t.Errorf("nothing was emitted and no goldens are committed under %s", dir)
		}
		return
	case err != nil:
		t.Fatal(err)
	}
	for name := range emitted {
		t.Errorf("%s was emitted and has no golden; run with UPDATE_GOLDEN=1", name)
	}
}
