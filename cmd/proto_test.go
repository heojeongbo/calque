package cmd_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/xli/xlitest"
	"github.com/stretchr/testify/require"

	"github.com/heojeongbo/calque/calquetest"
	"github.com/heojeongbo/calque/cmd"
	ormproto "github.com/heojeongbo/calque/proto/orm"
)

func TestProtoExport(t *testing.T) {
	// A consumer needs neither the calque checkout nor a configured project.
	t.Chdir(t.TempDir())
	got := xlitest.Run(t, cmd.NewCmdRoot(cmd.Registry(), nil), "proto", "export", "--out", "imports")
	require.NoError(t, got.Err)
	var protos []string
	require.NoError(t, fs.WalkDir(ormproto.Files(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		want, err := fs.ReadFile(ormproto.Files(), path)
		require.NoError(t, err)
		body, err := os.ReadFile(filepath.Join("imports", path))
		require.NoError(t, err)
		require.Equal(t, want, body, path)
		if strings.HasSuffix(path, ".proto") {
			protos = append(protos, path)
		}
		return nil
	}))
	// Compile every public entry point, including service-only order/patch_op,
	// using only the export and the compiler's standard protobuf definitions.
	_, err := calquetest.Compile(t.Context(), []string{"imports"}, protos...)
	require.NoError(t, err)
}

func TestProtoExportRequiresDestination(t *testing.T) {
	for _, args := range [][]string{{"proto"}, {"proto", "export"}, {"proto", "export", "-o", ""}} {
		got := xlitest.Run(t, cmd.NewCmdRoot(cmd.Registry(), nil), args...)
		require.Error(t, got.Err)
		require.NotContains(t, got.Stdout, "exported")
	}
}

func TestProtoExportPreservesExistingDestination(t *testing.T) {
	for _, kind := range []string{"directory", "file", "symlink", "dangling symlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			out := filepath.Join(root, "imports")
			marker := filepath.Join(root, "original")
			require.NoError(t, os.WriteFile(marker, []byte("keep"), 0o600))
			switch kind {
			case "directory":
				require.NoError(t, os.Mkdir(out, 0o755))
			case "file":
				require.NoError(t, os.WriteFile(out, []byte("keep"), 0o600))
			case "symlink":
				require.NoError(t, os.Symlink(marker, out))
			case "dangling symlink":
				require.NoError(t, os.Symlink(filepath.Join(root, "missing"), out))
			}
			got := xlitest.Run(t, cmd.NewCmdRoot(cmd.Registry(), nil), "proto", "export", "-o", out)
			require.ErrorIs(t, got.Err, fs.ErrExist)
			body, err := os.ReadFile(marker)
			require.NoError(t, err)
			require.Equal(t, "keep", string(body))
			switch kind {
			case "directory":
				entries, err := os.ReadDir(out)
				require.NoError(t, err)
				require.Empty(t, entries)
			case "file":
				body, err := os.ReadFile(out)
				require.NoError(t, err)
				require.Equal(t, "keep", string(body))
			default:
				_, err := os.Readlink(out)
				require.NoError(t, err)
			}
		})
	}
}
