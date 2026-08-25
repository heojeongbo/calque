package gen

import (
	"github.com/heojeongbo/calque/schema"
)

// CodecTable is the transform a store puts each type through, as data.
//
// Every backend wrote the same switch: a few types it treats specially, an edge
// that takes its target's key's codec, and identity for everything else. Two of
// those three arms were the same in all three backends and the edge arm was
// byte-identical, which is to say a fix to one was a fix to one.
//
// A table rather than a method because there is nothing to decide: which codec a
// type gets is a fact about the store, and a fact is data. What is left in code
// is the two rules that are the same wherever the table came from, and they are
// below.
type CodecTable map[schema.Type]CodecName

// Codec is the transform one prop's value goes through.
//
// Two rules, and neither is the table's: an edge is stored as its target's key,
// so its codec is the target's; and a type the table does not name is stored as
// it arrives.
//
// It cannot fail. An edge whose target has no key falls through to the table,
// which is what all the backends did by writing the guard into the condition --
// schema.Build refuses that schema long before a backend sees it, so the arm is
// unreachable rather than lenient.
func (t CodecTable) Codec(p schema.Prop) CodecName {
	if e, ok := p.(*schema.Edge); ok {
		if key, err := e.TargetKey(); err == nil {
			return t.Codec(key)
		}
	}
	if c, ok := t[p.Type()]; ok {
		return c
	}
	return CodecIdentity
}
