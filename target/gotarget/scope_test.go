package gotarget_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// scopedFiles generates the scope fixture and returns the emitted files by
// their path.
func scopedFiles(t *testing.T) map[string]string {
	t.Helper()
	out := generate(t, defaultConfig, "scoped.proto", "scoped_svc.proto")
	files := map[string]string{}
	for _, name := range out.Names() {
		body, _ := out.Body(name)
		files[name] = string(body)
	}
	return files
}

func find(t *testing.T, files map[string]string, suffix string) string {
	t.Helper()
	for name, body := range files {
		if strings.HasSuffix(name, suffix) {
			return body
		}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	t.Fatalf("no emitted file ends in %s; got %v", suffix, names)
	return ""
}

// TestScopeContractIsOneQuestion: declaring the path is what lets the
// application answer once instead of once per entity, so the contract must
// carry exactly the basis's method and nothing else.
func TestScopeContractIsOneQuestion(t *testing.T) {
	body := find(t, scopedFiles(t), "server/bare/scope.g.go")

	require.Contains(t, body, "type Scope interface {")
	require.Contains(t, body, "OrgScope(ctx context.Context) (predicate.Org, error)")
	for _, other := range []string{"TeamScope(", "MemberScope(", "RegionScope("} {
		require.NotContains(t, body, other,
			"the contract asks for the basis only; %s is derived from the declared path", other)
	}
}

// TestScopeDerivesThePath: the wall for a row two hops out has to compose in
// the order the path declares, innermost hop last.
func TestScopeDerivesThePath(t *testing.T) {
	body := find(t, scopedFiles(t), "server/bare/scoped.g.go")

	// The basis applies the predicate directly.
	require.Contains(t, body, "func OrgScoped(ctx context.Context, sc Scope) (predicate.Org, error)")
	require.Regexp(t, `func OrgScoped\(.*\n(?s:.*?)return p, nil`, body)

	// One hop.
	require.Contains(t, body, "func TeamScoped(ctx context.Context, sc Scope) (predicate.Team, error)")
	require.Contains(t, body, "return team.HasOrgWith(p), nil")

	// Two hops, composed outside-in.
	require.Contains(t, body, "func MemberScoped(ctx context.Context, sc Scope) (predicate.Member, error)")
	require.Contains(t, body, "return member.HasTeamWith(team.HasOrgWith(p)), nil")
}

// TestScopeSkipsWhatAnswersToNobody: `none` is a real answer, and an entity
// that gives it gets no wall and no dead call.
func TestScopeSkipsWhatAnswersToNobody(t *testing.T) {
	body := find(t, scopedFiles(t), "server/bare/scoped.g.go")

	require.NotContains(t, body, "func RegionScoped(")
	require.NotContains(t, body, "RegionScoped(ctx, s.Scope)")
}

// TestScopeElsewhereIsSaidInTheOutput: `none` and `elsewhere` generate the same
// nothing, and they are different claims. Somebody reading the generated
// server to find out whether a read is walled should learn there that the
// answer is deliberate, and which of the two it is.
func TestScopeElsewhereIsSaidInTheOutput(t *testing.T) {
	body := find(t, scopedFiles(t), "server/bare/scoped.g.go")

	require.NotContains(t, body, "func LedgerScoped(")
	require.NotContains(t, body, "LedgerScoped(ctx, s.Scope)")
	require.Contains(t, body, "// Ledger is narrowed by the application, not here")

	// Region says the other thing, and gets no such note.
	require.NotContains(t, body, "// Region is narrowed by the application")
}

// TestScopeReachesEveryRead is the one that matters. A wall that Get honours
// and List does not is not a wall; the whole failure this vocabulary exists to
// prevent is a read nobody narrowed.
func TestScopeReachesEveryRead(t *testing.T) {
	body := find(t, scopedFiles(t), "server/bare/scoped.g.go")

	for _, op := range []string{"Get", "Patch", "Erase", "List"} {
		start := strings.Index(body, "TeamServiceServer) "+op+"(ctx")
		require.GreaterOrEqual(t, start, 0, "Team has no %s to narrow", op)
		// The narrowing has to be inside the method that reads, not merely
		// somewhere in the file.
		end := strings.Index(body[start:], "\nfunc ")
		if end < 0 {
			end = len(body) - start
		}
		require.Contains(t, body[start:start+end], "TeamScoped(ctx, s.Scope)",
			"Team's %s does not narrow", op)
	}
}

// TestScopeIsCarriedNotOptional: a scope that can be left off is a scope that
// will be, so it is a parameter rather than an option, and the aggregate hands
// its own down.
func TestScopeIsCarriedNotOptional(t *testing.T) {
	files := scopedFiles(t)
	entity := find(t, files, "server/bare/scoped.g.go")
	store := find(t, files, "server/bare/store.g.go")

	require.Contains(t, entity, "func NewTeamServiceServer(db *ent.Client, scope Scope)")
	require.Contains(t, entity, "return TeamServiceServer{Db: db, Scope: scope}")

	require.Contains(t, store, "func NewServer(db *ent.Client, scope Scope) Server")
	require.Contains(t, store, "NewTeamServiceServer(s.Db, s.Scope)")
	require.Contains(t, store, "NewRegionServiceServer(s.Db, s.Scope)",
		"an unscoped entity still comes from the same aggregate")
}

// TestScopeFailsClosedWhenMissing: the constructors take a scope, so a nil one
// means a composite literal skipped it. That used to be a server with no wall
// and no complaint, which is the failure the whole annotation exists to
// prevent, so it refuses to read instead of quietly widening.
func TestScopeFailsClosedWhenMissing(t *testing.T) {
	files := scopedFiles(t)
	contract := find(t, files, "server/bare/scope.g.go")
	entity := find(t, files, "server/bare/scoped.g.go")

	require.Contains(t, contract, "var ErrNoScope = errors.New(")
	require.Contains(t, entity, "return nil, ErrNoScope")
	require.NotRegexp(t, `if sc == nil \{\n\t\treturn nil, nil\n`, entity,
		"a missing scope must not read as no narrowing")
}

// TestUnscopedIsSaidOutLoud: running without a wall is legitimate -- the
// deployment seeding itself, the resolver that authenticates the caller the
// scope is about -- and it should be a value somebody wrote, not an absence.
func TestUnscopedIsSaidOutLoud(t *testing.T) {
	contract := find(t, scopedFiles(t), "server/bare/scope.g.go")

	require.Contains(t, contract, "type Unscoped struct{}")
	require.Contains(t, contract,
		"func (Unscoped) OrgScope(context.Context) (predicate.Org, error) { return nil, nil }")
}

// TestUnscopedSchemaIsUnchanged: narrowing is opt-in, and a schema that never
// says the word must emit what it emitted before there was one.
func TestUnscopedSchemaIsUnchanged(t *testing.T) {
	out := generate(t, defaultConfig)
	for _, name := range out.Names() {
		require.NotContains(t, name, "scope.g.go")
		body, _ := out.Body(name)
		require.NotContains(t, string(body), "Scope",
			"%s mentions a scope in a schema that declares none", name)
	}
}
