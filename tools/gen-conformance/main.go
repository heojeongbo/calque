// Command gen-conformance regenerates the TypeScript the conformance suite
// runs.
//
// The suite's whole point is that generated code is *executed* rather than
// byte-compared: every bug the reviews found in the TypeScript targets --
// a read that corrupted the store, a patch that overwrote fields nobody sent,
// an edge that could never be re-pointed -- passed every golden test there
// was, because a golden proves what was emitted and not what it does.
//
// So the committed tree under ts/packages/conformance/generated is calque's
// own output plus protoc-gen-es's, wired to compile and run. It is generated
// rather than hand-written for the same reason the goldens are, and a drift
// test holds it current.
//
// Usage:
//
//	go run ./tools/gen-conformance
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/heojeongbo/calque/backend/dexie"
	"github.com/heojeongbo/calque/backend/memory"
	"github.com/heojeongbo/calque/calquetest"
	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/ormcompat"
	"github.com/heojeongbo/calque/target/ts"
)

// Root is where the generated tree lives, relative to the repository root.
const Root = "ts/packages/conformance/generated"

// esParam is protoc-gen-es's option string. Extensionless imports, because
// that is what calque's ts target emits by default and the two have to agree
// on how they name each other.
const esParam = "target=ts,import_extension=none"

// esPlugin is where `cd ts && pnpm install` leaves protoc-gen-es. Relative to
// the repository root like Root, because that is where the tool and its drift
// test both run.
const esPlugin = "ts/packages/conformance/node_modules/.bin/protoc-gen-es"

// Pair is one store the suite runs the same checks against.
type Pair struct {
	// Dir is the subdirectory of Root this pair's output goes in.
	Dir string
	// Config is a complete calque.yaml body selecting the pair.
	Config string
	// Registry is the build that emits it.
	Registry func() *gen.Registry
}

// Pairs is every TypeScript store, plus the compatibility mode that
// reproduces the predecessor's index spelling.
//
// dexie runs twice on purpose. `compat: none` is what a new schema should
// use; `compat: orm-ts` reproduces protoc-gen-orm-ts, which declares an index
// under a prop's proto name while the row carries its JSON name -- and the
// suite measures what that does to a lookup instead of asserting it.
func Pairs() []Pair {
	return []Pair{
		{
			Dir:    "dexie",
			Config: "version: 1\ntargets:\n  - {target: ts, backend: dexie}\ndexie:\n  compat: none\n",
			Registry: func() *gen.Registry {
				return gen.NewRegistry().Target(ts.New()).Backend(dexie.New())
			},
		},
		{
			Dir:    "dexie-compat",
			Config: "version: 1\ntargets:\n  - {target: ts, backend: dexie}\n",
			Registry: func() *gen.Registry {
				return gen.NewRegistry().Target(ts.New()).Backend(dexie.New())
			},
		},
		{
			Dir:    "memory",
			Config: "version: 1\ntargets:\n  - {target: ts, backend: memory}\n",
			Registry: func() *gen.Registry {
				return gen.NewRegistry().Target(ts.New()).Backend(memory.New())
			},
		},
	}
}

// Corpus is what the suite runs against: the fixtures whose contracts carry
// the vocabulary shapes, so every generated operation exists to be called.
//
// erased is the rich one -- soft delete, a version guard, a unique edge as a
// lookup key, an immutable prop, a nullable one. naming is the multi-word one,
// which is the whole of conformance item 4.
var Corpus = []string{
	"erased.proto", "erased_svc.proto",
	"naming.proto", "naming_svc.proto",
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "gen-conformance: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	files, err := Generate(context.Background())
	if err != nil {
		return err
	}
	if err := os.RemoveAll(Root); err != nil {
		return err
	}
	for name, body := range files {
		p := filepath.Join(Root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, body, 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintf(os.Stderr, "gen-conformance: %d files\n", len(files))
	return nil
}

// Generate produces the whole tree in memory, keyed by its path under Root.
//
// It is exported so the drift test can compare without writing anything.
func Generate(ctx context.Context) (map[string][]byte, error) {
	req, err := calquetest.CompileRequest(ctx,
		[]string{"testdata/proto/valid", "proto/orm"}, "", Corpus...)
	if err != nil {
		return nil, err
	}
	s, reg, err := ormcompat.ParseFiles(req)
	if err != nil {
		return nil, err
	}

	// A plugin reads its parameter off the request, not off argv, so
	// protoc-gen-es gets a request of its own -- same corpus, its options,
	// plus the vocabulary: an annotated message imports orm.proto, so the
	// module protoc-gen-es writes for it imports the vocabulary's module, and
	// a tree missing that does not compile.
	esReq, err := calquetest.CompileRequest(ctx,
		[]string{"testdata/proto/valid", "proto/orm"}, esParam, esCorpus()...)
	if err != nil {
		return nil, err
	}
	es, err := calquetest.Run(ctx, []string{esPlugin}, esReq)
	if err != nil {
		return nil, fmt.Errorf("protoc-gen-es: %w", err)
	}

	out := map[string][]byte{}
	for _, p := range Pairs() {
		cfg, err := gen.ParseConfig([]byte(p.Config), "calque.yaml")
		if err != nil {
			return nil, err
		}
		emitted, err := gen.Run(s, cfg, p.Registry(), gen.WithDescriptors(req, reg))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Dir, err)
		}
		for _, name := range emitted.Names() {
			body, _ := emitted.Body(name)
			out[p.Dir+"/"+name] = body
		}
		for _, f := range es {
			out[p.Dir+"/"+f.Name] = f.Body
		}
	}
	return out, nil
}

// esCorpus is the corpus plus the vocabulary an annotated message imports.
func esCorpus() []string {
	return append(append([]string{}, Corpus...),
		"orm.proto",
		"orm/options.proto",
		"orm/index.proto",
		"orm/ref.proto",
		"orm/rpc.proto",
		"orm/scope.proto",
		"orm/type.proto",
	)
}
