package memory_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/heojeongbo/calque/backend/dexie"
	"github.com/heojeongbo/calque/backend/memory"
	"github.com/heojeongbo/calque/calquetest"
	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/ormcompat"
	"github.com/heojeongbo/calque/schema"
)

func parse(t *testing.T, file string) *schema.Schema {
	t.Helper()
	req, err := calquetest.CompileRequest(t.Context(),
		[]string{"../../testdata/proto/valid", "../../testdata/proto/_upstream"}, "", file)
	require.NoError(t, err)
	s, err := ormcompat.Parse(req)
	require.NoError(t, err)
	return s
}

func entity(t *testing.T, s *schema.Schema, name string) *schema.Entity {
	t.Helper()
	e, ok := s.Get(name)
	require.True(t, ok, "%s is missing", name)
	return e
}

func configured(t *testing.T, section string) *memory.Backend {
	t.Helper()
	b := memory.New()
	doc := "version: 1\ntargets:\n  - {target: ts, backend: memory}\n" + section
	cfg, err := gen.ParseConfig([]byte(doc), "calque.yaml")
	require.NoError(t, err)
	require.NoError(t, b.Configure(cfg, "memory"))
	return b
}

// TestCapabilities: the reference store holds what it holds, and says no where
// the runtime genuinely cannot.
func TestCapabilities(t *testing.T) {
	caps := configured(t, "").Capabilities()
	require.True(t, caps.UniqueCompoundIndex, "scan-checked, and still a constraint")
	require.False(t, caps.PartialIndex, "no predicate-narrowed uniqueness")
	require.False(t, caps.BinaryKey, "Key is string | number")
	require.True(t, caps.Transactions)
	require.True(t, caps.Supports(gen.CodecUUIDString))
}

// TestDenyChangesTheClaim: deny makes a shortfall reachable through a real
// registered backend, which is what the refusal machinery is tested with.
func TestDenyChangesTheClaim(t *testing.T) {
	b := configured(t, "memory:\n  deny: [unique_compound_index]\n")
	require.False(t, b.Capabilities().UniqueCompoundIndex)

	s := parse(t, "apptest.proto")
	found := gen.CheckCapabilities(s, b)
	require.NotEmpty(t, found, "apptest's slug index is unique and compound")
	require.Equal(t, gen.ShortfallUniqueCompoundIndex, found[0].Kind)

	_, refused := found.Partition(b)
	require.NotEmpty(t, refused, "strict, and nothing accepted")

	accepting := configured(t, "memory:\n  deny: [unique_compound_index]\n  accept: [unique_compound_index]\n")
	accepted, refused := gen.CheckCapabilities(s, accepting).Partition(accepting)
	require.NotEmpty(t, accepted)
	require.Empty(t, refused, "the named kind is let through")
}

func TestDenyIsChecked(t *testing.T) {
	b := memory.New()
	cfg, err := gen.ParseConfig([]byte("version: 1\ntargets:\n  - {target: ts, backend: memory}\nmemory:\n  deny: [uniqe]\n"), "calque.yaml")
	require.NoError(t, err)
	err = b.Configure(cfg, "memory")
	require.ErrorContains(t, err, `deny "uniqe"`)
	require.ErrorContains(t, err, "unique_compound_index")
}

func TestAcceptKindIsChecked(t *testing.T) {
	b := memory.New()
	cfg, err := gen.ParseConfig([]byte("version: 1\ntargets:\n  - {target: ts, backend: memory}\nmemory:\n  accept: [uniqe_compound_index]\n"), "calque.yaml")
	require.NoError(t, err)
	err = b.Configure(cfg, "memory")
	require.ErrorContains(t, err, `accept "uniqe_compound_index"`)
	require.ErrorContains(t, err, "calque knows:")
}

// TestMaxIndexArityIsAClaim: an arity cap exists to exercise the refusal.
func TestMaxIndexArityIsAClaim(t *testing.T) {
	b := configured(t, "memory:\n  max_index_arity: 1\n")
	s := parse(t, "apptest.proto")

	var kinds []gen.ShortfallKind
	for _, sf := range gen.CheckCapabilities(s, b) {
		kinds = append(kinds, sf.Kind)
	}
	require.Contains(t, kinds, gen.ShortfallIndexArity, "slug has two members")
}

// TestCodecsAgreeWithDexie is conformance item 7 across the two TypeScript
// stores: same codec name, same stored representation, a row can move.
func TestCodecsAgreeWithDexie(t *testing.T) {
	s := parse(t, "apptest.proto")
	user := entity(t, s, "apptest.User")

	m, d := memory.New(), dexie.New()
	for _, p := range user.Props() {
		mc, err := m.Codec(p)
		require.NoError(t, err)
		dc, err := d.Codec(p)
		require.NoError(t, err)
		require.Equal(t, dc, mc, "%s", p.Name())
	}
}

// TestSchemaExpr declares the same candidate keys the dexie schema string
// carries, structurally.
func TestSchemaExpr(t *testing.T) {
	b := configured(t, "")

	for _, tc := range []struct {
		file, entity, want string
	}{
		{"apptest.proto", "apptest.Tenant",
			`{ key: "id", indexes: [{ paths: ["alias"], unique: true }] }`},
		{"apptest.proto", "apptest.User",
			`{ key: "id", indexes: [{ paths: ["alias", "tenant.id"], unique: true }] }`},
		{"erased.proto", "erasedtest.Credential",
			`{ key: "id", indexes: [{ paths: ["holder.id"], unique: true }, { paths: ["username"], unique: true }] }`},
	} {
		t.Run(tc.entity, func(t *testing.T) {
			got, err := b.SchemaExpr(entity(t, parse(t, tc.file), tc.entity))
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

// TestHiddenUniqueIndexIsStillHeld: hidden means "not a lookup", not "not a
// constraint". Keys() excludes hidden indexes because nothing looks a row up
// by one, but the store still has to hold the uniqueness -- silently dropping
// it is the exact failure conformance item 3 is about.
func TestHiddenUniqueIndexIsStillHeld(t *testing.T) {
	s := parse(t, "hidden.proto")
	got, err := configured(t, "").SchemaExpr(entity(t, s, "hiddentest.Ticket"))
	require.NoError(t, err)
	require.Equal(t,
		`{ key: "id", indexes: [{ paths: ["serial"], unique: true }] }`,
		got)
}

// TestQueryPathIsTheRowsShape: nested for an edge, value-spelled, no compat.
func TestQueryPathIsTheRowsShape(t *testing.T) {
	s := parse(t, "naming.proto")
	device := entity(t, s, "namingtest.Device")

	p, ok := device.Prop("token_hash")
	require.True(t, ok)
	path, err := memory.New().QueryPath(p)
	require.NoError(t, err)
	require.Equal(t, "tokenHash", path, "the row carries the JSON name; there is no compat to say otherwise")

	tenant, ok := entity(t, parse(t, "apptest.proto"), "apptest.User").Prop("tenant")
	require.True(t, ok)
	path, err = memory.New().QueryPath(tenant)
	require.NoError(t, err)
	require.Equal(t, "tenant.id", path)
}
