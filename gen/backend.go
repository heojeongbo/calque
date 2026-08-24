package gen

import (
	"github.com/heojeongbo/calque/schema"
)

// CodecName is the transform a value goes through on its way into and out of
// storage.
//
// The name is the contract. A Go backend picks it; a runtime adapter implements
// it. That split is deliberate: protoc-gen-orm-ts inlined `uuid.u8_str(...)`
// into the generated code in six places, which made the generated file's
// meaning depend on one store's idea of what a key looks like.
type CodecName string

const (
	// CodecIdentity stores the value as it arrives.
	CodecIdentity CodecName = "identity"
	// CodecUUIDString stores a uuid as canonical hyphenated text. IndexedDB
	// cannot index a byte array, and SQL drivers overwhelmingly write uuids
	// this way, so it is what both existing targets converge on.
	CodecUUIDString CodecName = "uuid-string"
	// CodecUUIDBytes stores a uuid as its sixteen bytes.
	CodecUUIDBytes CodecName = "uuid-bytes"
	// CodecTimeEpochMillis stores a time as milliseconds since the epoch.
	CodecTimeEpochMillis CodecName = "time-epoch-millis"
	// CodecTimeNative stores a time as whatever the store's own time type is.
	CodecTimeNative CodecName = "time-native"
	// CodecJSON stores a value as a document.
	CodecJSON CodecName = "json"
)

// Capabilities is what a backend can do, in the terms a schema is written in.
//
// Every entry is here because some schema is expressible in proto and not
// expressible in some store, and naming the difference is what lets calque
// refuse at generate time instead of shipping something that quietly does
// something else.
type Capabilities struct {
	// UniqueCompoundIndex: the store enforces uniqueness across more than one
	// property.
	//
	// This is the entry that earns the whole type. ent writes
	// index.Fields("alias").Edges("tenant").Unique() and the database holds it.
	// Dexie has no unique form of a compound index, so protoc-gen-orm-ts
	// emitted `[alias+tenant.id]` without the `&` and said nothing -- and the
	// consuming application later carried a schema version bump to recover from
	// an index that had gone non-unique in production.
	UniqueCompoundIndex bool

	// PartialIndex: the store can index only the rows matching a predicate,
	// which is what a unique index on a softly-erasing entity needs. Without
	// it, an erased row goes on holding the name it had forever.
	PartialIndex bool

	// BinaryKey: a byte string can be a key or an index member.
	BinaryKey bool

	// Transactions: a read and a dependent write can be made atomic, which
	// runtime-enforced uniqueness and optimistic locking both need.
	Transactions bool

	// MaxIndexArity is the largest compound index the store supports; 0 means
	// no limit.
	MaxIndexArity int

	// Codecs is every CodecName this backend's runtime implements. The core
	// checks that every codec the backend chooses for a prop is in here, so a
	// backend cannot name a transform nobody wrote.
	Codecs []CodecName
}

// Supports reports whether the backend implements the named codec.
func (c Capabilities) Supports(codec CodecName) bool {
	for _, have := range c.Codecs {
		if have == codec {
			return true
		}
	}
	return false
}

// Backend is a storage engine calque can target.
//
// It contributes no syntax. What it contributes is what the store can do and
// what transform a value goes through on its way in. Where a value lives in a
// record — the store's own path and spelling — is the backend's private
// business, asked concretely by the target that pairs with it; see
// docs/architecture.md#target-specific-backend-extensions.
//
// It used to contribute more. There was a Lower step producing a per-entity
// Table — a table name, a primary key, a list of indexes, a path per prop,
// and an Extra bag — modelled neutrally so a target could read a store's
// decisions without knowing which store. No target ever did: both ask their
// own backend directly, because the questions worth asking turned out to be
// store-specific ones, and a neutral answer to a store-specific question is a
// stub. Carrying the layer anyway meant every backend maintained a second
// description of itself that nothing read.
type Backend interface {
	// Name is the value of `backend:` in the config, and the key of this
	// backend's own options section.
	Name() string

	Capabilities() Capabilities

	// Configure claims this backend's config section. Called once, before
	// anything is emitted, so a bad option fails before a file is rendered.
	Configure(cfg *Config, section string) error

	// Strict reports whether a capability shortfall stops generation.
	//
	// Capabilities states facts; this states policy, and they are separate on
	// purpose. A backend reproducing an older generator bug for bug answers
	// false, and the shortfall is reported on stderr instead of refusing —
	// otherwise adopting calque on an existing schema would generate nothing at
	// all, which is not a migration anyone can perform. It answers true once
	// the constraint is meant to be real.
	Strict() bool

	// Codec names the transform a prop's value goes through.
	//
	// Run checks the answer for every prop of every entity against
	// Capabilities.Codecs, so a backend cannot name a transform its runtime
	// does not implement.
	Codec(p schema.Prop) (CodecName, error)
}
