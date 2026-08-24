// Package conformance is docs/conformance.md as code.
//
// That document lists what two targets have to agree about and promises a
// suite "written once against the contract and run against every backend,
// which is what makes a second backend cheap and a second language honest".
// For its first several versions the suite was prose; this package is the
// function it promised and never had.
//
// [Run] applies every generate-time check to one target×backend pair over the
// shared corpus. [Emit] is its non-asserting half, for the language-side
// harnesses that run generated code against a live store. The runtime checks
// -- a stale write refused, a key round-tripping, a constraint held -- live in
// each runtime package's own tests today and in the language harnesses as they
// arrive; what belongs here is everything a compile can prove.
package conformance

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/heojeongbo/calque/calquetest"
	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/ormcompat"
)

// Pair is one target×backend combination under test.
type Pair struct {
	// Name names the subtest: "ts+dexie", "go+entsql", "service".
	Name string

	// Config is a complete calque.yaml body selecting the pair.
	Config string

	// Registry is the build under test -- usually cmd.Registry(); a fork
	// passes its own, which is how a third-party target buys the same checks.
	Registry *gen.Registry

	// Param is the plugin parameter string, for a target that reads one -- the
	// Go target wants protoc-gen-go's flags.
	Param string

	// Files overrides the corpus files to compile, for a pair whose target
	// cannot read the whole corpus. Empty means all of it.
	Files []string

	// ImportPaths overrides where the corpus is read from, for a build the
	// shared corpus cannot reach -- a vendored consumer or a -trimpath binary,
	// neither of which carries calque's testdata. Empty means the shared
	// corpus.
	ImportPaths []string
}

// Corpus is the proto tree every pair is checked against: calque's own valid
// fixtures, resolved relative to this source file so an out-of-tree import
// reads them straight out of the module cache.
//
// Two build modes cannot reach it, and Emit says so by name instead of
// failing on an open() nobody can place: `go mod vendor` copies packages
// without their testdata, and -trimpath makes the resolved path relative to
// nothing. Both set Pair.ImportPaths to a corpus of their own.
func Corpus() (importPaths []string, files []string) {
	_, self, _, _ := runtime.Caller(0)
	root := filepath.Dir(filepath.Dir(self))
	return []string{
			filepath.Join(root, "testdata/proto/valid"),
			filepath.Join(root, "testdata/proto/_upstream"),
		}, []string{
			"apptest.proto", "apptest_svc.proto",
			"erased.proto", "erased_svc.proto",
			"naming.proto", "naming_svc.proto",
		}
}

// Emit compiles the corpus and runs the pair over it, with no assertions:
// the input to a language-side harness, and to Run.
func Emit(ctx context.Context, p Pair) (*gen.Output, error) {
	paths, files := Corpus()
	if len(p.ImportPaths) > 0 {
		paths = p.ImportPaths
	} else if _, err := os.Stat(paths[0]); err != nil {
		return nil, fmt.Errorf(
			"conformance: the shared corpus is not at %s: %w\n"+
				"\tit resolves relative to calque's source and travels in the module cache;\n"+
				"\ta vendored or -trimpath build does not carry it -- set Pair.ImportPaths\n"+
				"\t(and Files) to a corpus of your own", paths[0], err)
	}
	if len(p.Files) > 0 {
		files = p.Files
	}

	req, err := calquetest.CompileRequest(ctx, paths, p.Param, files...)
	if err != nil {
		return nil, err
	}
	s, reg, err := ormcompat.ParseFiles(req)
	if err != nil {
		return nil, err
	}
	cfg, err := gen.ParseConfig([]byte(p.Config), "calque.yaml")
	if err != nil {
		return nil, err
	}
	return gen.Run(s, cfg, p.Registry, gen.WithDescriptors(req, reg))
}

// Run applies every generate-time conformance check to the pair.
//
// The checks are the table at the end of docs/conformance.md, in the order the
// items are numbered. An item whose machinery does not exist yet skips with
// its name and its reason -- loudly, because a silent skip is how a promise
// quietly stops being kept.
func Run(t *testing.T, p Pair) {
	t.Helper()

	out, err := Emit(t.Context(), p)
	if err != nil {
		t.Fatalf("%s does not generate the corpus: %v", p.Name, err)
	}

	t.Run("coverage", func(t *testing.T) { checkCoverage(t, p, out) })
	t.Run("operations", func(t *testing.T) {
		// Item 2 is the one open conformance item: which operations exist is a
		// property of the schema, and no layer derives them yet. The check is
		// defined -- every declared op appears in the pair's emitted surface --
		// and it goes green with the operations layer, not before.
		t.Skip("conformance item 2 is open: the operations layer does not exist yet; " +
			"the TypeScript target still emits get only from rpc: {crud: true}")
	})
}

// checkCoverage is item 1: the same schema must produce the same entities.
//
// The check is a committed manifest per pair -- the names of every emitted
// file -- diffed golden-style, because which files an entity becomes is each
// target's own naming rule and a second spelling of it here would be exactly
// the duplication this repository deletes. A target that silently drops an
// entity changes its manifest; a run that changes its manifest on purpose
// rewrites it with UPDATE_GOLDEN=1 and reviews the diff.
func checkCoverage(t *testing.T, p Pair, out *gen.Output) {
	t.Helper()

	path := filepath.Join("testdata", "manifest", p.Name+".txt")
	var body []byte
	for _, name := range out.Names() {
		body = append(body, name...)
		body = append(body, '\n')
	}

	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Log("manifest rewritten")
		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no manifest for %s; run with UPDATE_GOLDEN=1", p.Name)
	}
	if string(want) != string(body) {
		t.Errorf("the set of files %s emits changed:\n%s", p.Name,
			calquetest.FirstDiff(string(want), string(body)))
	}
}
