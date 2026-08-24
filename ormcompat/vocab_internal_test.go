package ormcompat

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/heojeongbo/calque/ormopt"
)

// TestUnknownReachesNestedOptions is the check behind the fork's safety story.
//
// Unknown bytes land on the message that could not name them, and the
// vocabulary grows by nesting: `list` is a field of RpcOptions, one level
// below where a shallow check looks. A calque predating the word must refuse
// a schema that says it -- "upgrade calque", by name -- not drop four bytes
// and generate no List in silence. This builds exactly that wire shape: a
// MessageOptions whose nested RpcOptions carries a field this binary does not
// know.
func TestUnknownReachesNestedOptions(t *testing.T) {
	// rpc { <field 99: varint 1> } -- an RpcOptions field from a newer
	// vocabulary, spelled directly in wire bytes.
	inner := protowire.AppendTag(nil, 99, protowire.VarintType)
	inner = protowire.AppendVarint(inner, 1)

	outer := protowire.AppendTag(nil, 2, protowire.BytesType) // MessageOptions.rpc
	outer = protowire.AppendBytes(outer, inner)

	opts := &ormopt.MessageOptions{}
	require.NoError(t, proto.Unmarshal(outer, opts))

	require.Empty(t, opts.ProtoReflect().GetUnknown(),
		"the unknown bytes are on the nested message, which is the point")
	require.True(t, unknown(opts),
		"a shallow check answers false here, and a schema written against a newer vocabulary generates silently less")

	// And a fully known option answers false, or every schema would refuse.
	known := &ormopt.MessageOptions{}
	known.SetRpc(&ormopt.RpcOptions{})
	known.GetRpc().SetCrud(true)
	require.False(t, unknown(known))
}
