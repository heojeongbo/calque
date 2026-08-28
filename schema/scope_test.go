package schema_test

import (
	"testing"

	"github.com/heojeongbo/calque/schema"
	"github.com/stretchr/testify/require"
)

func scopeFixture(t *testing.T, tenantScope, userScope schema.ScopeSpec) ([]*schema.Entity, error) {
	t.Helper()

	tenantKey := schema.NewField(schema.FieldSpec{
		Names: schema.Names{Proto: "id", Value: "id"}, Number: 1,
		Type: schema.TypeUUID, Unique: true, Immutable: true, HasDefault: true,
	})
	tenant := schema.NewEntity(schema.EntitySpec{
		FullName: "apptest.Tenant", Name: "Tenant", Package: "apptest",
		File: "apptest/tenant.proto", Generate: true,
		Fields: []*schema.Field{tenantKey},
		Rpc:    schema.RpcSet{schema.OpGet: true},
		Scope:  tenantScope,
	})
	tenant.SetKey(tenantKey)

	userKey := schema.NewField(schema.FieldSpec{
		Names: schema.Names{Proto: "id", Value: "id"}, Number: 1,
		Type: schema.TypeUUID, Unique: true, Immutable: true, HasDefault: true,
	})
	tenantEdge := schema.NewEdge(schema.EdgeSpec{
		Names: schema.Names{Proto: "tenant", Value: "tenant"}, Number: 2,
		TargetName: "apptest.Tenant",
	})
	user := schema.NewEntity(schema.EntitySpec{
		FullName: "apptest.User", Name: "User", Package: "apptest",
		File: "apptest/user.proto", Generate: true,
		Fields: []*schema.Field{userKey},
		Edges:  []*schema.Edge{tenantEdge},
		Rpc:    schema.RpcSet{schema.OpGet: true},
		Scope:  userScope,
	})
	user.SetKey(userKey)

	es := []*schema.Entity{tenant, user}
	_, err := schema.Build(es)
	return es, err
}

func TestScopeSilentSchemaIsUnchanged(t *testing.T) {
	es, err := scopeFixture(t, schema.ScopeSpec{}, schema.ScopeSpec{})
	require.NoError(t, err)
	require.False(t, es[1].IsScoped())
	require.Nil(t, es[1].ScopeBasis())
}

func TestScopeResolvesPath(t *testing.T) {
	es, err := scopeFixture(t,
		schema.ScopeSpec{Declared: true, Basis: true},
		schema.ScopeSpec{Declared: true, Via: []schema.Ref{{Name: "tenant", Number: 2}}},
	)
	require.NoError(t, err)

	tenant, user := es[0], es[1]
	require.True(t, tenant.IsScopeBasis())
	require.Equal(t, tenant, tenant.ScopeBasis())

	require.True(t, user.IsScoped())
	require.Len(t, user.ScopePath(), 1)
	require.Equal(t, schema.ProtoName("tenant"), user.ScopePath()[0].Name())
	require.Equal(t, tenant, user.ScopeBasis())
}

func TestScopeRefusesSilenceOnceAnythingDeclares(t *testing.T) {
	_, err := scopeFixture(t, schema.ScopeSpec{Declared: true, Basis: true}, schema.ScopeSpec{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "apptest.User")
	require.Contains(t, err.Error(), "does not say how it is reached")
}

func TestScopeNoneIsAccepted(t *testing.T) {
	es, err := scopeFixture(t,
		schema.ScopeSpec{Declared: true, Basis: true},
		schema.ScopeSpec{Declared: true, None: true},
	)
	require.NoError(t, err)
	require.False(t, es[1].IsScoped())
}

func TestScopeRefusesTwoArms(t *testing.T) {
	_, err := scopeFixture(t,
		schema.ScopeSpec{Declared: true, Basis: true},
		schema.ScopeSpec{Declared: true, None: true, Via: []schema.Ref{{Name: "tenant", Number: 2}}},
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "alternatives")
}

func TestScopeRefusesEmptyDeclaration(t *testing.T) {
	_, err := scopeFixture(t, schema.ScopeSpec{Declared: true, Basis: true}, schema.ScopeSpec{Declared: true})
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not say anything")
}

func TestScopeRefusesMissingBasis(t *testing.T) {
	_, err := scopeFixture(t,
		schema.ScopeSpec{Declared: true, None: true},
		schema.ScopeSpec{Declared: true, None: true},
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no entity says")
}

func TestScopeRefusesTwoBases(t *testing.T) {
	_, err := scopeFixture(t,
		schema.ScopeSpec{Declared: true, Basis: true},
		schema.ScopeSpec{Declared: true, Basis: true},
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "only one scope basis")
}

func TestScopeRefusesPathShortOfBasis(t *testing.T) {
	// User declares a path to itself-ish: the hop lands on Tenant, but Tenant
	// is not the basis here, so the path arrives nowhere the set applies.
	_, err := scopeFixture(t,
		schema.ScopeSpec{Declared: true, None: true},
		schema.ScopeSpec{Declared: true, Via: []schema.Ref{{Name: "tenant", Number: 2}}},
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "is not the basis")
}

func TestScopeRefusesRenamedRef(t *testing.T) {
	_, err := scopeFixture(t,
		schema.ScopeSpec{Declared: true, Basis: true},
		schema.ScopeSpec{Declared: true, Via: []schema.Ref{{Name: "tenant", Number: 7}}},
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "is field 2, not 7")
}
