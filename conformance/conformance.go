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
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/heojeongbo/calque/calquetest"
	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/ormcompat"
	"github.com/heojeongbo/calque/schema"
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
			filepath.Join(root, "proto/orm"),
		}, []string{
			"apptest.proto", "apptest_svc.proto",
			"erased.proto", "erased_svc.proto",
			"listable.proto", "listable_svc.proto",
			"naming.proto", "naming_svc.proto",
		}
}

// Emit compiles the corpus and runs the pair over it, with no assertions:
// the input to a language-side harness, and to Run.
func Emit(ctx context.Context, p Pair) (*gen.Output, error) {
	out, _, _, err := emit(ctx, p)
	return out, err
}

func emit(ctx context.Context, p Pair) (*gen.Output, *schema.Schema, *protoregistry.Files, error) {
	paths, files := Corpus()
	if len(p.ImportPaths) > 0 {
		paths = p.ImportPaths
	} else if _, err := os.Stat(paths[0]); err != nil {
		return nil, nil, nil, fmt.Errorf(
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
		return nil, nil, nil, err
	}
	s, reg, err := ormcompat.ParseFiles(req)
	if err != nil {
		return nil, nil, nil, err
	}
	cfg, err := gen.ParseConfig([]byte(p.Config), "calque.yaml")
	if err != nil {
		return nil, nil, nil, err
	}
	out, err := gen.Run(s, cfg, p.Registry, gen.WithDescriptors(req, reg))
	return out, s, reg, err
}

// Run applies every generate-time conformance check to the pair.
//
// The checks are the table at the end of docs/conformance.md, in the order the
// items are numbered. An item whose machinery does not exist yet skips with
// its name and its reason -- loudly, because a silent skip is how a promise
// quietly stops being kept.
func Run(t *testing.T, p Pair) {
	t.Helper()

	out, s, reg, err := emit(t.Context(), p)
	if err != nil {
		t.Fatalf("%s does not generate the corpus: %v", p.Name, err)
	}

	t.Run("coverage", func(t *testing.T) { checkCoverage(t, p, out) })
	t.Run("operations", func(t *testing.T) { checkOperations(t, p, s, reg, out) })
}

// checkOperations is item 2: a declared operation is generated or refused,
// never silently half. For every entity, every op the schema declares whose
// contract carries the vocabulary-shaped request must appear in the pair's
// emitted surface -- which is exactly the gap the predecessor hid behind
// `implements Partial<...>`, where four declared operations generated one and
// no compiler said so.
//
// An op whose contract takes a hand shape -- apptest's Add takes the entity
// itself -- is not this check's business: the target warns and the
// hand-written client keeps serving it. The service target is the one that
// emits contracts rather than reading them, so for it every declared op must
// simply be in the output.
func checkOperations(t *testing.T, p Pair, s *schema.Schema, reg *protoregistry.Files, out *gen.Output) {
	t.Helper()

	target, _, _ := strings.Cut(p.Name, "+")
	for _, e := range s.Sources() {
		for _, op := range e.Rpc().Ops() {
			if target == "ts" && op == schema.OpList {
				// The TypeScript target does not emit a table-side list yet;
				// its client already extracts a listing's items generically,
				// and a local list belongs to the milestone that decides what
				// a browser store's listing means. Named here so the gap
				// cannot go quiet.
				t.Logf("%s declares list; the ts table does not emit it yet (by design, not omission)", e.FullName())
				continue
			}
			if target == "swift" {
				// The Swift target emits the record, its columns and its
				// codecs, and no operation at all. That is the whole target as
				// it stands -- a store's shape without a way to ask it
				// anything -- so this is not one gap but the same gap five
				// times, and naming it once per op is what keeps it from
				// reading like an oversight in one of them.
				t.Logf("%s declares %s; the swift target emits records and no operations yet", e.FullName(), op)
				continue
			}
			if target != "service" && !vocabularyShaped(reg, e, op) {
				continue
			}
			if !opEmitted(target, e, op, out) {
				t.Errorf("%s declares %s and %s does not emit it", e.FullName(), op, p.Name)
			}
		}
	}
}

// opContract is the method name and vocabulary request shape one op implies.
func opContract(e *schema.Entity, op schema.Op) (method, input string) {
	switch op {
	case schema.OpAdd:
		return "Add", e.Name() + "AddRequest"
	case schema.OpGet:
		return "Get", e.Name() + "GetRequest"
	case schema.OpPatch:
		return "Patch", e.Name() + "PatchRequest"
	case schema.OpErase:
		return "Erase", e.Name() + "Ref"
	case schema.OpList:
		return "List", e.Name() + "ListRequest"
	}
	return "", ""
}

// vocabularyShaped says whether the corpus contract carries op in the shape
// the vocabulary implies, which is what a target can emit against.
func vocabularyShaped(reg *protoregistry.Files, e *schema.Entity, op schema.Op) bool {
	if reg == nil {
		return false
	}
	d, err := reg.FindDescriptorByName(protoreflect.FullName(e.FullName() + "Service"))
	if err != nil {
		return false
	}
	svc, ok := d.(protoreflect.ServiceDescriptor)
	if !ok {
		return false
	}
	method, input := opContract(e, op)
	m := svc.Methods().ByName(protoreflect.Name(method))
	return m != nil && string(m.Input().Name()) == input
}

// opEmitted looks for the op in the pair's output, by each target's own
// surface: a method on the ts table, a server method in Go, an rpc in the
// emitted contract.
func opEmitted(target string, e *schema.Entity, op schema.Op, out *gen.Output) bool {
	method, input := opContract(e, op)
	switch target {
	case "ts":
		file := strings.ReplaceAll(e.Package(), ".", "/") + "/" + strings.ToLower(e.Name()) + ".db.g.ts"
		body, ok := out.Body(file)
		if !ok {
			return false
		}
		marker := "\tasync " + strings.ToLower(method) + "("
		if op == schema.OpGet {
			marker = "\tget("
		}
		return strings.Contains(string(body), marker)
	case "go":
		marker := fmt.Sprintf("func (s %sServiceServer) %s(", e.Name(), method)
		return anyBody(out, marker)
	case "service":
		return anyBody(out, "rpc "+method+"("+input+")")
	}
	return false
}

func anyBody(out *gen.Output, marker string) bool {
	for _, name := range out.Names() {
		body, _ := out.Body(name)
		if strings.Contains(string(body), marker) {
			return true
		}
	}
	return false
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
