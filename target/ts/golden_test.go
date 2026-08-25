package ts_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/heojeongbo/calque/backend/dexie"
	"github.com/heojeongbo/calque/backend/memory"
	"github.com/heojeongbo/calque/calquetest"
	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/ormcompat"
	"github.com/heojeongbo/calque/target/ts"
)

// generate runs the target over the fixture the way the plugin does.
func generate(t *testing.T, cfgDoc string) *gen.Output {
	t.Helper()
	return generateWith(t, cfgDoc, gen.NewRegistry().Target(ts.New()).Backend(dexie.New()))
}

func generateWith(t *testing.T, cfgDoc string, r *gen.Registry) *gen.Output {
	t.Helper()

	// The whole valid corpus, not just apptest: erased carries soft delete, a
	// version guard, a unique edge as a lookup key, an immutable prop and a
	// nullable one; naming carries the multi-word candidate keys conformance
	// item 4 is about. What the emitters make of those shapes belongs in the
	// committed goldens, not only in the environment-gated reference run.
	req, err := calquetest.CompileRequest(t.Context(),
		[]string{"../../testdata/proto/valid", "../../proto/orm"}, "",
		"apptest.proto", "apptest_svc.proto",
		"erased.proto", "erased_svc.proto",
		"listable.proto", "listable_svc.proto",
		"naming.proto", "naming_svc.proto")
	require.NoError(t, err)

	s, files, err := ormcompat.ParseFiles(req)
	require.NoError(t, err)

	cfg, err := gen.ParseConfig([]byte(cfgDoc), "calque.yaml")
	require.NoError(t, err)

	out, err := gen.Run(s, cfg, r, gen.WithDescriptors(req, files))
	require.NoError(t, err)
	return out
}

const defaultConfig = "version: 1\ntargets:\n  - {target: ts, backend: dexie}\n"

// TestGolden pins the emitted bytes.
//
// Byte fidelity is the whole point of this target's first version: the diff
// against the generator being replaced is the review, so a change in whitespace
// is a change in behaviour as far as this test is concerned.
//
// UPDATE_GOLDEN=1 rewrites them.
func TestGolden(t *testing.T) {
	calquetest.Golden(t, "testdata/golden", generate(t, defaultConfig))
}

// TestGoldenMemory pins the same corpus over the memory backend: the same
// control flow with the store's share answered differently -- _get and _find
// for the lookups, a structured schema literal, the memory runtime's import.
// The pair of golden trees is the seam made visible: diff them and every line
// that differs is a line the backend owns.
func TestGoldenMemory(t *testing.T) {
	calquetest.Golden(t, "testdata/golden_memory", generateWith(t,
		"version: 1\ntargets:\n  - {target: ts, backend: memory}\n",
		gen.NewRegistry().Target(ts.New()).Backend(memory.New())))
}

// TestRuntimeSpecifierIsConfigurable: the import the generated code carries is
// a setting, not a constant. It is the only line that is meant to differ from
// the predecessor's output.
func TestRuntimeSpecifierIsConfigurable(t *testing.T) {
	out := generate(t, `
version: 1
targets:
  - {target: ts, backend: dexie}
ts:
  runtime: "@protobuf-orm/runtime"
`)
	body, ok := out.Body("apptest/user.db.g.ts")
	require.True(t, ok)
	require.Contains(t, string(body), `from "@protobuf-orm/runtime";`)
	require.NotContains(t, string(body), "@heojeongbo/calque-dexie")
}

// TestTablesNeedAService: an entity with no service is modelled and not stored,
// which is how the predecessor decides and therefore how the file set is
// decided.
func TestTablesNeedAService(t *testing.T) {
	req, err := calquetest.CompileRequest(t.Context(),
		[]string{"../../testdata/proto/valid", "../../proto/orm"}, "",
		"apptest.proto") // no _svc
	require.NoError(t, err)

	s, files, err := ormcompat.ParseFiles(req)
	require.NoError(t, err)
	cfg, err := gen.ParseConfig([]byte(defaultConfig), "calque.yaml")
	require.NoError(t, err)

	r := gen.NewRegistry().Target(ts.New()).Backend(dexie.New())
	out, err := gen.Run(s, cfg, r, gen.WithDescriptors(req, files))
	require.NoError(t, err)

	require.Equal(t, []string{"apptest/client.g.ts"}, out.Names(),
		"client.g.ts is emitted even when empty; db.g.ts and the tables are not")
}

// TestPbImportIsRelativeToTheTable: this corpus is deliberately flat, so its
// tables sit one directory below the modules they import -- and the specifier
// that used to be emitted resolved to nothing at all. Nobody noticed because
// no golden was ever compiled. The function's own cases are in
// module_internal_test.go.
func TestPbImportIsRelativeToTheTable(t *testing.T) {
	out := generate(t, defaultConfig)
	body, ok := out.Body("erasedtest/credential.db.g.ts")
	require.True(t, ok)
	require.Contains(t, string(body), `from "../erased_pb"`,
		"the table is a directory below the module it imports")
	require.NotContains(t, string(body), `from "./erased_pb"`)
}
