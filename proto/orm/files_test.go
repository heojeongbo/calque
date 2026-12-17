package ormproto_test

import (
	"io/fs"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	ormproto "github.com/heojeongbo/calque/proto/orm"
)

func TestPublicBundle(t *testing.T) {
	var names []string
	require.NoError(t, fs.WalkDir(ormproto.Files(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, path)
		}
		return err
	}))
	require.ElementsMatch(t, []string{
		"LICENSE", "README.md", "orm.proto", "orm/index.proto", "orm/options.proto",
		"orm/order.proto", "orm/patch_op.proto", "orm/ref.proto", "orm/rpc.proto",
		"orm/scope.proto", "orm/type.proto",
	}, names, "publish the whole public vocabulary, without Go sources or the private decoder")
	license, err := fs.ReadFile(ormproto.Files(), "LICENSE")
	require.NoError(t, err)
	want, err := os.ReadFile("../../LICENSE")
	require.NoError(t, err)
	require.Equal(t, want, license, "the distributed license must match the module license")
}
