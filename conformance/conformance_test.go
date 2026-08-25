package conformance_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/heojeongbo/calque/backend/dexie"
	"github.com/heojeongbo/calque/backend/entsql"
	"github.com/heojeongbo/calque/backend/grdb"
	"github.com/heojeongbo/calque/backend/memory"
	"github.com/heojeongbo/calque/calquetest"
	"github.com/heojeongbo/calque/conformance"
	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/ormcompat"
	"github.com/heojeongbo/calque/target/gotarget"
	"github.com/heojeongbo/calque/target/service"
	"github.com/heojeongbo/calque/target/swifttarget"
	"github.com/heojeongbo/calque/target/ts"
)

// pairs is every target×backend combination this build ships, checked by the
// same suite -- which is the sentence docs/conformance.md ends on, running.
func pairs() []conformance.Pair {
	return []conformance.Pair{
		{
			Name:     "ts+dexie",
			Config:   "version: 1\ntargets:\n  - {target: ts, backend: dexie}\n",
			Registry: gen.NewRegistry().Target(ts.New()).Backend(dexie.New()),
		},
		{
			Name:     "ts+memory",
			Config:   "version: 1\ntargets:\n  - {target: ts, backend: memory}\n",
			Registry: gen.NewRegistry().Target(ts.New()).Backend(memory.New()),
		},
		{
			Name:     "go+entsql",
			Config:   "version: 1\ntargets:\n  - {target: go, backend: entsql}\n",
			Registry: gen.NewRegistry().Target(gotarget.New()).Backend(entsql.New()),
			Param:    "module=example.com,default_api_level=API_OPAQUE",
			// One Go package per pair: the target refuses entities split
			// across packages. naming stays out of every Go pair because it
			// carries no go_package, which protogen refuses.
			Files: []string{"apptest.proto", "apptest_svc.proto"},
		},
		{
			// erased is where the unique-edge Ref arm lives -- the shape the
			// service and TypeScript targets agreed on while this one refused
			// it, which is the cross-target disagreement this pair now holds.
			Name:     "go+entsql-erased",
			Config:   "version: 1\ntargets:\n  - {target: go, backend: entsql}\n",
			Registry: gen.NewRegistry().Target(gotarget.New()).Backend(entsql.New()),
			Param:    "module=example.com,default_api_level=API_OPAQUE",
			Files:    []string{"erased.proto", "erased_svc.proto"},
		},
		{
			// A second Go pair rather than a wider first one: the target
			// refuses entities split across Go packages, and listable is the
			// pair where every operation -- list included -- has a
			// vocabulary-shaped contract to be checked against, which apptest
			// deliberately does not.
			Name:     "go+entsql-listable",
			Config:   "version: 1\ntargets:\n  - {target: go, backend: entsql}\n",
			Registry: gen.NewRegistry().Target(gotarget.New()).Backend(entsql.New()),
			Param:    "module=example.com,default_api_level=API_OPAQUE",
			Files:    []string{"listable.proto", "listable_svc.proto"},
		},
		{
			// The fourth target and the fourth backend, here because the
			// sentence above says every combination this build ships and a
			// build that grew one without growing a pair would make it false
			// quietly.
			Name:     "swift+grdb",
			Config:   "version: 1\ntargets:\n  - {target: swift, backend: grdb}\n",
			Registry: gen.NewRegistry().Target(swifttarget.New()).Backend(grdb.New()),
		},
		{
			Name:     "service",
			Config:   "version: 1\ntargets:\n  - target: service\n",
			Registry: gen.NewRegistry().Target(service.New()),
			// The entity protos only: compiling the hand-written contracts too
			// would put two declarations of every request message in one
			// package.
			Files: []string{"apptest.proto", "erased.proto", "listable.proto", "naming.proto"},
		},
	}
}

func TestPairs(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.Name, func(t *testing.T) { conformance.Run(t, p) })
	}
}

// TestUniquenessIsRefused is item 3 through a registered backend: a constraint
// the store cannot hold is refused at generate time, the refusal names the
// index and the kind, and accepting it is a decision the config writes down.
func TestUniquenessIsRefused(t *testing.T) {
	denied := conformance.Pair{
		Name: "ts+memory-denied",
		Config: "version: 1\ntargets:\n  - {target: ts, backend: memory}\n" +
			"memory:\n  deny: [unique_compound_index]\n",
		Registry: gen.NewRegistry().Target(ts.New()).Backend(memory.New()),
	}
	_, err := conformance.Emit(t.Context(), denied)
	require.Error(t, err, "the index would be created and would not be unique, and nothing would say so")
	require.ErrorContains(t, err, "cannot enforce a unique index over 2 properties")
	require.ErrorContains(t, err, "apptest.User.{indexes}(slug)")
	require.ErrorContains(t, err, "unique_compound_index",
		"the hint names the kind a config would accept")

	accepted := denied
	accepted.Config += "  accept: [unique_compound_index]\n"
	_, err = conformance.Emit(t.Context(), accepted)
	require.NoError(t, err, "an accepted shortfall generates, and warns on every build")
}

// TestNamesAreNeverInterchanged is item 4's static half: with the spelling
// fixed, no emitted store path or query path carries a proto name where the
// row carries a value name -- and the two spellings the compat mode splits
// apart are visibly split, which is the reproduced bug being reproduced on
// purpose rather than by accident.
func TestNamesAreNeverInterchanged(t *testing.T) {
	fixed := conformance.Pair{
		Name: "ts+dexie-none",
		Config: "version: 1\ntargets:\n  - {target: ts, backend: dexie}\n" +
			"dexie:\n  compat: none\n",
		Registry: gen.NewRegistry().Target(ts.New()).Backend(dexie.New()),
	}
	out, err := conformance.Emit(t.Context(), fixed)
	require.NoError(t, err)

	device, ok := out.Body("namingtest/device.db.g.ts")
	require.True(t, ok)
	require.Contains(t, string(device), `"&id,&tokenHash,&deviceId"`,
		"the schema declares what the row carries")
	require.NotContains(t, string(device), "token_hash",
		"no store path spells the proto name")
	require.Contains(t, string(device), "{ tokenHash: k }",
		"and the query asks for the same spelling the schema declared")

	compat := fixed
	compat.Config = "version: 1\ntargets:\n  - {target: ts, backend: dexie}\n"
	out, err = conformance.Emit(t.Context(), compat)
	require.NoError(t, err)

	device, ok = out.Body("namingtest/device.db.g.ts")
	require.True(t, ok)
	require.Contains(t, string(device), `"&id,&token_hash,[device_id]"`,
		"compat declares the index under the proto name")
	require.Contains(t, string(device), "{ tokenHash: k }",
		"while the query asks under the value name -- declared under one name, queried under another, which is the bug, reproduced and reported")
}

// TestStoresAgreeOnRepresentation is item 7 at generate time: every registered
// backend names the same codec for the same key, so the stores hold the same
// bytes and a row can move between them. The runtime halves -- a malformed key
// rejected the same way everywhere -- live in each runtime package's tests.
func TestStoresAgreeOnRepresentation(t *testing.T) {
	paths, files := conformance.Corpus()
	req, err := calquetest.CompileRequest(t.Context(), paths, "", files...)
	require.NoError(t, err)
	s, err := ormcompat.Parse(req)
	require.NoError(t, err)

	backends := []gen.Backend{dexie.New(), memory.New(), entsql.New()}
	for _, e := range s.Entities() {
		key := e.Key()
		want, err := backends[0].Codec(key)
		require.NoError(t, err)
		for _, b := range backends[1:] {
			got, err := b.Codec(key)
			require.NoError(t, err)
			require.Equal(t, want, got, "%s: %s and %s disagree on the key's codec",
				e.FullName(), backends[0].Name(), b.Name())
		}
	}
}
