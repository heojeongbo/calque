package ormopt_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/heojeongbo/calque/calquetest"
)

// additions is every name calque added to the vocabulary beyond upstream's.
//
// The vocabulary stopped being a copy the day `list` was added: upstream's
// numbering stays frozen here as a subset, and this table is the whole of the
// difference, spelled out so that a future upstream release claiming one of
// these names or numbers is a loud test failure rather than an annotation
// silently meaning two things. An entry's field strings use the same shape
// the drift comparison prints, so a mismatch names itself.
var additions = struct {
	// messages calque declared that upstream does not have.
	messages map[string][]string
	// fields calque added to upstream's own messages.
	fields map[string][]string
}{
	messages: map[string][]string{
		"RpcList": {
			"1 disabled bool ",
			"2 filters message Ref",
		},
		"Scope": {
			"1 via message Ref",
			"2 none bool ",
			"3 basis bool ",
			"4 elsewhere bool ",
		},
	},
	fields: map[string][]string{
		"RpcOptions": {
			"20 list message RpcList",
		},
		"MessageOptions": {
			"20 scope message Scope",
		},
	},
}

// TestVendoredIsUpstreamPlusAdditions compares proto/calque/orm against the
// real upstream files in testdata/proto/_upstream, message by message and
// field by field: upstream's shape exactly, plus exactly the additions table.
//
// calque carries a superset of a contract it does not control, and a superset
// is only safe while something says where it ends. Refreshing the vocabulary
// is: replace testdata/proto/_upstream, run this test, and fix what it names
// -- including an upstream release that grew into a number calque took, which
// fails here by name instead of colliding in somebody's schema.
//
// Names are compared without their package, since differing there is the whole
// point of the copy. Numbers and types are compared exactly, since agreeing
// there is the whole point of the copy.
func TestVendoredIsUpstreamPlusAdditions(t *testing.T) {
	vendored := shapeOf(t, []string{"../proto"},
		"calque/orm/orm.proto",
		"calque/orm/options.proto",
		"calque/orm/index.proto",
		"calque/orm/ref.proto",
		"calque/orm/rpc.proto",
		"calque/orm/scope.proto",
		"calque/orm/type.proto",
	)
	upstream := shapeOf(t, []string{"../testdata/proto/_upstream"},
		"orm.proto",
		"orm/options.proto",
		"orm/index.proto",
		"orm/ref.proto",
		"orm/rpc.proto",
		"orm/type.proto",
	)

	// The expectation is upstream plus the additions, built here so the
	// comparison below stays total: every difference is either in the table
	// or a failure.
	for name, fields := range additions.messages {
		require.NotContains(t, upstream.Messages, name,
			"upstream now declares %s, which calque added first; the two vocabularies collide and one of them has to move", name)
		upstream.Messages[name] = fields
	}
	for name, fields := range additions.fields {
		require.Contains(t, upstream.Messages, name,
			"additions.fields extends %s, which upstream no longer has", name)
		for _, f := range fields {
			num, _, _ := strings.Cut(f, " ")
			for _, existing := range upstream.Messages[name] {
				require.False(t, strings.HasPrefix(existing, num+" "),
					"upstream's %s now claims field %s, which calque numbered %q; the two vocabularies collide and calque's addition has to move", name, num, f)
			}
		}
		merged := append(append([]string{}, upstream.Messages[name]...), fields...)
		sort.Strings(merged)
		upstream.Messages[name] = merged
	}

	assertSameShape(t, upstream, vendored,
		"the vendored vocabulary is not upstream plus the additions table; a difference\n"+
			"here means a proto annotated with (orm.*) decodes into something calque does\n"+
			"not mean -- or an addition nobody wrote down")
}

// TestGeneratedMatchesProto pins the committed ormopt/*.pb.go to the committed
// proto/calque/orm/*.proto.
//
// Editing a .proto and forgetting to run `go run ./tools/gen-ormopt` leaves Go
// that compiles perfectly and reads the wrong field, which is the exact failure
// calque exists to produce in other people's code.
func TestGeneratedMatchesProto(t *testing.T) {
	source := shapeOf(t, []string{"../proto"},
		"calque/orm/orm.proto",
		"calque/orm/options.proto",
		"calque/orm/index.proto",
		"calque/orm/ref.proto",
		"calque/orm/rpc.proto",
		"calque/orm/scope.proto",
		"calque/orm/type.proto",
	)

	var linked []protoreflect.FileDescriptor
	protoregistry.GlobalFiles.RangeFilesByPackage("calque.orm", func(fd protoreflect.FileDescriptor) bool {
		linked = append(linked, fd)
		return true
	})
	require.NotEmpty(t, linked, "no calque.orm files are registered; is ormopt linked?")

	assertSameShape(t, source, shapeOfFiles(linked),
		"ormopt is stale; run `go run ./tools/gen-ormopt` and commit the result")
}

// TestGoPackageMatchesModule pins every vendored proto's go_package to this
// module's path.
//
// It is not a style check. protoc-gen-go is told `module=<this module>` and
// refuses any file whose go_package does not sit under that prefix, so a
// mismatch does not produce wrong Go -- it produces no Go at all, and only when
// someone next runs `go run ./tools/gen-ormopt`, which may be months later.
// Renaming the module and forgetting these six lines is how that happens; it
// already did once, and the module path is case-sensitive, so a rename that
// only changes capitalisation counts.
func TestGoPackageMatchesModule(t *testing.T) {
	mod, err := os.ReadFile("../go.mod")
	require.NoError(t, err)

	var module string
	for line := range strings.Lines(string(mod)) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			module = strings.TrimSpace(rest)
			break
		}
	}
	require.NotEmpty(t, module, "no module line in go.mod")

	want := module + "/ormopt"

	files, err := filepath.Glob("../proto/calque/orm/*.proto")
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, path := range files {
		src, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Contains(t, string(src), `option go_package = "`+want+`";`,
			"%s: go_package must be %q, or gen-ormopt cannot run", path, want)
	}
}

// assertSameShape compares two vocabularies key by key, so a failure names the
// message that differs instead of printing both vocabularies in full.
func assertSameShape(t *testing.T, want, got shape, why string) {
	t.Helper()

	for name, wantFields := range want.Messages {
		gotFields, ok := got.Messages[name]
		require.True(t, ok, "%s\nmessage %s is missing", why, name)
		require.Equal(t, wantFields, gotFields, "%s\nmessage %s", why, name)
	}
	for name := range got.Messages {
		require.Contains(t, want.Messages, name, "%s\nmessage %s is unexpected", why, name)
	}

	for name, wantValues := range want.Enums {
		gotValues, ok := got.Enums[name]
		require.True(t, ok, "%s\nenum %s is missing", why, name)
		require.Equal(t, wantValues, gotValues, "%s\nenum %s", why, name)
	}
	for name := range got.Enums {
		require.Contains(t, want.Enums, name, "%s\nenum %s is unexpected", why, name)
	}

	require.Equal(t, want.Extensions, got.Extensions, "%s\nextensions", why)
}

// shape is a vocabulary reduced to what has to agree: every message's fields by
// number, every enum's values by number, and every extension by number.
type shape struct {
	Messages   map[string][]string
	Enums      map[string][]string
	Extensions []string
}

func shapeOf(t *testing.T, importPaths []string, files ...string) shape {
	t.Helper()

	fds, err := calquetest.Compile(t.Context(), importPaths, files...)
	require.NoError(t, err)
	return shapeOfFiles(fds)
}

func shapeOfFiles(fds []protoreflect.FileDescriptor) shape {
	s := shape{Messages: map[string][]string{}, Enums: map[string][]string{}}
	for _, fd := range fds {
		msgs := fd.Messages()
		for i := range msgs.Len() {
			m := msgs.Get(i)
			var fields []string
			fs := m.Fields()
			for j := range fs.Len() {
				f := fs.Get(j)
				fields = append(fields, fmt.Sprintf("%d %s %s %s",
					f.Number(), f.Name(), f.Kind(), local(f.Message())))
			}
			sort.Strings(fields)
			s.Messages[string(m.Name())] = fields
		}

		enums := fd.Enums()
		for i := range enums.Len() {
			e := enums.Get(i)
			var values []string
			vs := e.Values()
			for j := range vs.Len() {
				v := vs.Get(j)
				values = append(values, fmt.Sprintf("%d %s", v.Number(), v.Name()))
			}
			sort.Strings(values)
			s.Enums[string(e.Name())] = values
		}

		exts := fd.Extensions()
		for i := range exts.Len() {
			x := exts.Get(i)
			s.Extensions = append(s.Extensions, fmt.Sprintf("%d %s on %s -> %s",
				x.Number(), x.Name(), x.ContainingMessage().FullName(), local(x.Message())))
		}
	}
	sort.Strings(s.Extensions)
	return s
}

// local strips the proto package from a message reference, which is the one
// difference between the two vocabularies that is intended.
func local(m protoreflect.MessageDescriptor) string {
	if m == nil {
		return ""
	}
	full := string(m.FullName())
	if i := strings.LastIndex(full, "."); i >= 0 {
		return full[i+1:]
	}
	return full
}

// TestUserFacingMatchesVendored: the vocabulary a schema is written against
// (proto/orm, package orm — calque's published superset) and the one calque
// decodes with (proto/calque/orm, package calque.orm) must agree number for
// number on everything the internal copy vendors. The published tree may
// carry more — upstream's order and patch_op files travel with it for
// schemas that use them — but a message both trees have is one message, or
// an annotation means two things depending on which file resolved it.
func TestUserFacingMatchesVendored(t *testing.T) {
	vendored := shapeOf(t, []string{"../proto"},
		"calque/orm/orm.proto",
		"calque/orm/options.proto",
		"calque/orm/index.proto",
		"calque/orm/ref.proto",
		"calque/orm/rpc.proto",
		"calque/orm/scope.proto",
		"calque/orm/type.proto",
	)
	user := shapeOf(t, []string{"../proto/orm"},
		"orm.proto",
		"orm/options.proto",
		"orm/index.proto",
		"orm/ref.proto",
		"orm/rpc.proto",
		"orm/scope.proto",
		"orm/type.proto",
	)

	for name, want := range vendored.Messages {
		got, ok := user.Messages[name]
		require.True(t, ok, "proto/orm does not declare %s, which calque decodes", name)
		require.Equal(t, want, got, "message %s: the published vocabulary and the decoding one disagree", name)
	}
	for name, want := range vendored.Enums {
		got, ok := user.Enums[name]
		require.True(t, ok, "proto/orm does not declare enum %s", name)
		require.Equal(t, want, got, "enum %s", name)
	}
	require.Equal(t, vendored.Extensions, user.Extensions,
		"the two trees must hang the same extensions off the same descriptor options")

	// The published tree also carries upstream's order and patch_op files,
	// which calque does not vendor internally -- they travel with the tree so
	// a schema using them upstream-side keeps compiling. Nothing else pins
	// them, so this does: they must be upstream's, exactly.
	extras := shapeOf(t, []string{"../proto/orm"},
		"orm/order.proto",
		"orm/patch_op.proto",
	)
	upstreamExtras := shapeOf(t, []string{"../testdata/proto/_upstream"},
		"orm/order.proto",
		"orm/patch_op.proto",
	)
	assertSameShape(t, upstreamExtras, extras,
		"the published tree's order/patch_op files have drifted from upstream's")
}
