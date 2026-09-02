package entname_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/heojeongbo/calque/internal/entname"
)

func TestPascal(t *testing.T) {
	for in, want := range map[string]string{
		"user_info":    "UserInfo",
		"full_name":    "FullName",
		"user_id":      "UserID",
		"device_id":    "DeviceID",
		"token_hash":   "TokenHash",
		"id":           "ID",
		"alias":        "Alias",
		"date_updated": "DateUpdated",
		"full-admin":   "FullAdmin",
		"work_window":  "WorkWindow",
		"utc_offset":   "UtcOffset",
		"":             "",
	} {
		require.Equal(t, want, entname.Pascal(in), "Pascal(%q)", in)
	}
}

func TestCamel(t *testing.T) {
	for in, want := range map[string]string{
		"user_info": "userInfo",
		"user_id":   "userID",
		"device_id": "deviceID",
		"alias":     "alias",
		"":          "",
	} {
		require.Equal(t, want, entname.Camel(in), "Camel(%q)", in)
	}
}

// TestEntAndProtocDisagree is the whole reason this package exists.
//
// A generator emitting both ent code and protobuf code has to spell the same
// field two ways, and they differ exactly where an initialism is involved.
func TestEntAndProtocDisagree(t *testing.T) {
	// ent says DeviceID; protoc-gen-go says DeviceId.
	require.Equal(t, "DeviceID", entname.Pascal("device_id"))
	require.NotEqual(t, "DeviceId", entname.Pascal("device_id"))

	// And they agree where no initialism is involved, which is what makes the
	// disagreement easy to miss.
	require.Equal(t, "TokenHash", entname.Pascal("token_hash"))
}

// TestAcronymsMatchEnt reads ent's own list out of the module cache and
// compares it.
//
// Without this, an ent release that adds an acronym silently renames a column
// setter -- SetUtcOffset becomes SetUTCOffset -- and the generated code stops
// compiling with an error about a field nobody removed. With it, the failure
// says "ent's acronym list changed", which is the actual problem.
func TestAcronymsMatchEnt(t *testing.T) {
	path := entFuncsPath(t)
	if path == "" {
		// A skip is honest on a developer's cold machine and a lie in CI: the
		// machine this guard exists for is exactly the one that starts with an
		// empty cache, so there the workflow seeds ent first and an empty cache
		// means the seeding broke, not that there is nothing to check.
		if os.Getenv("CI") != "" {
			t.Fatal("ent is not in the module cache; CI seeds it before the suite, so the drift guard would silently not run")
		}
		t.Skip("ent is not in the module cache")
	}

	src, err := os.ReadFile(path)
	require.NoError(t, err)

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, 0)
	require.NoError(t, err)

	var got []string
	ast.Inspect(f, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "ruleset" {
			return true
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			arr, ok := lit.Type.(*ast.ArrayType)
			if !ok {
				return true
			}
			if ident, ok := arr.Elt.(*ast.Ident); !ok || ident.Name != "string" {
				return true
			}
			for _, elt := range lit.Elts {
				bl, ok := elt.(*ast.BasicLit)
				if !ok || bl.Kind != token.STRING {
					continue
				}
				s, err := strconv.Unquote(bl.Value)
				require.NoError(t, err)
				got = append(got, s)
			}
			return false
		})
		return false
	})

	require.NotEmpty(t, got, "could not find ent's acronym list in %s", path)
	require.Equal(t, got, entname.Acronyms,
		"ent's acronym list changed; copy it into entname.Acronyms — "+
			"until then every field whose name contains the new initialism is spelled wrong")
}

// TestNewestEntWins pins the ordering entFuncsPath picks by.
//
// The bug this forecloses is one character wide and invisible for years:
// reading the last glob match is reading the newest version right up until ent
// ships a v0.14.10, at which point the string sort puts v0.14.9 after it and the
// guard starts reading the release *before* the change it exists to notice. No
// cache holding only single-digit patches can tell you that, which is why the
// case is written down here rather than left to whatever is on disk.
func TestNewestEntWins(t *testing.T) {
	const cache = "/go/pkg/mod/entgo.io/"
	version := func(v string) []int { return entVersion(cache + "ent@" + v + "/entc/gen/func.go") }

	// The one the string sort gets backwards.
	require.True(t, olderVersion(version("v0.14.9"), version("v0.14.10")))

	// A prerelease is not the release it precedes.
	require.True(t, olderVersion(version("v0.15.0-rc1"), version("v0.15.0")))

	// And the ordinary comparisons, which the string sort happened to get right
	// and which have to keep working.
	require.True(t, olderVersion(version("v0.14.5"), version("v0.14.6")))
	require.False(t, olderVersion(version("v1.0.0"), version("v0.99.99")))
	require.False(t, olderVersion(version("v0.14.6"), version("v0.14.6")))
}

// entFuncsPath locates entc/gen/func.go in the newest ent the module cache
// holds.
//
// Which versions are down there is nobody's decision: calque depends on no ent,
// so nothing pins one. CI seeds whatever `@latest` resolves to and a developer
// accumulates whatever their other work pulled in.
func entFuncsPath(t *testing.T) string {
	t.Helper()

	out, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		return ""
	}
	cache := strings.TrimSpace(string(out))

	matches, err := filepath.Glob(filepath.Join(cache, "entgo.io", "ent@*", "entc", "gen", "func.go"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	// Newest, not last. These paths sort as strings, and as strings v0.14.9
	// comes after v0.14.10 -- so a cache holding both would be read for the
	// release *before* the one that changed the list, and the guard would pass
	// on a copy it had just gone stale against. Passing quietly on a stale copy
	// is the one failure this test exists to make impossible.
	newest := matches[0]
	for _, m := range matches[1:] {
		if olderVersion(entVersion(newest), entVersion(m)) {
			newest = m
		}
	}
	return newest
}

// entVersion pulls the numeric segments out of a cache path's `ent@vX.Y.Z`.
//
// The parse stops where the version stops being numeric, so a pseudo-version or
// an `-rc` yields the segments before it and sorts below the release it
// precedes. That is the order a guard asking "where is ent now" wants.
func entVersion(path string) []int {
	var ver string
	for _, seg := range strings.Split(filepath.ToSlash(path), "/") {
		if rest, ok := strings.CutPrefix(seg, "ent@"); ok {
			ver = strings.TrimPrefix(rest, "v")
			break
		}
	}

	var out []int
	for _, seg := range strings.Split(ver, ".") {
		n, err := strconv.Atoi(seg)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}

// olderVersion reports whether a precedes b, comparing segment by segment.
func olderVersion(a, b []int) bool {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}
