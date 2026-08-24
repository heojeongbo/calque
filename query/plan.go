// Package query is what a generated operation says it wants, in terms no
// storage engine owns.
//
// It replaces the shape protoc-gen-orm-ts had, where a generated method handed
// the runtime a closure over a Dexie table:
//
//	return this._query(t => t.where(q).first());
//
// A closure cannot be inspected. Nothing can ask it which index it uses, cache
// its result under a key, subscribe to it, or run it against a second store —
// and the generated file's *type* then depends on one store's query builder,
// so removing it later breaks every generated file and the runtime's public
// types at once. A plan is a value: a target emits it, an adapter interprets
// it, and a test can read it.
//
// This package existed once before, with tests and no callers, and was
// deleted for it — a design nothing exercises stops being a design. It is
// back because its consumer is: the TypeScript target renders every method it
// emits from these plans, which is what closes conformance item 2. Everything
// the deleted version carried for a reader who never came — OpList, an
// unindexed-scan lookup, sort terms, a per-arg codec — stays deleted, and
// returns with the target that reads it.
//
// A plan is deliberately free of any request-message shape. Where a lookup
// value lives in a Ref — which oneof, spelled how — is the request contract's
// business, which a target reads off the descriptor; carrying it here would
// encode one target's request layout into the neutral IR. What a plan says is
// what the operation is, which rows it touches, what it writes, and what
// guards it: the parts every language has to agree about.
package query

import "github.com/heojeongbo/calque/schema"

// Op is one storage operation.
type Op string

const (
	// OpGet reads exactly one row and fails when there is none.
	OpGet Op = "get"
	// OpInsert adds a row that must not already exist.
	OpInsert Op = "insert"
	// OpUpdate writes to a row that must already exist.
	OpUpdate Op = "update"
	// OpErase stamps a row's erased field, leaving it in place.
	OpErase Op = "erase"
	// OpDelete removes a row.
	OpDelete Op = "delete"
	// OpList reads the rows the filters match.
	OpList Op = "list"
)

// LookupKind is how rows are found.
type LookupKind string

const (
	// LookupPrimary finds by the entity's key.
	LookupPrimary LookupKind = "primary"
	// LookupIndex finds by a named candidate key.
	LookupIndex LookupKind = "index"
)

// Lookup says how a plan finds its rows.
type Lookup struct {
	Kind LookupKind

	// Index is the candidate key's schema name when Kind is LookupIndex.
	Index string

	// Args are indices into Plan.Args supplying each member, in member order.
	// Exactly one for LookupPrimary. Empty when the lookup is resolved through
	// the request's Ref as a whole — an update or an erase names its row the
	// same way a get does, and the target already knows how to read a Ref.
	Args []int
}

// Arg is one value a plan takes from the caller.
type Arg struct {
	// Name is the value's property on the request message, in the value
	// spelling — which for everything a write takes is also the prop's own
	// value name, because that is the request shape the vocabulary implies
	// and the service target emits.
	Name string

	// Optional says the value may be absent, so a target renders a presence
	// check rather than writing undefined into the store.
	Optional bool

	// Prop is what this argument is a value of, for its codec and its type.
	// Nil for an argument that is not a prop value — a force flag, a null
	// companion.
	Prop schema.Prop
}

// Assign is one value a write sets.
type Assign struct {
	// Prop is what is being written.
	Prop schema.Prop

	// Arg is an index into Plan.Args, when the value comes from the caller.
	Arg *int

	// Now stamps the store's clock. It is how an erase writes the erased time
	// and a write stamps the version without the caller supplying either.
	Now bool

	// Clear writes null when its Arg is set. It is how a patch's
	// `<field>_null` companion erases a value rather than setting it to zero —
	// a distinction proto's implicit presence cannot otherwise carry.
	Clear bool
}

// FilterKind is what one filter arm narrows by.
type FilterKind string

const (
	// FilterRef narrows to the rows a candidate key names -- any of them,
	// which is what makes a listing a superset of a get.
	FilterRef FilterKind = "ref"
	// FilterEdge narrows to the rows whose edge points at a given target.
	FilterEdge FilterKind = "edge"
)

// Filter is one arm of a listing's filter set. Arms are AND-combined: each
// filter a request carries narrows the listing further.
type Filter struct {
	Kind FilterKind

	// Edge is the relation, for FilterEdge.
	Edge *schema.Edge

	// Number is the arm's field number in the request contract: the edge's
	// own for FilterEdge, the key's for FilterRef -- the schema's numbers, so
	// a contract being replaced keeps its wire shape.
	Number int32
}

// Guard is an optimistic lock.
//
// The comparison must happen inside the write, not before it. The Go side of
// this ecosystem folds it into the UPDATE's WHERE clause, so the whole
// compare-and-swap is one statement; a store without that opens a
// transaction. Either way a stale write is refused and the caller is told,
// which is what conformance item 5 asserts.
type Guard struct {
	// Prop is the version prop.
	Prop schema.Prop
	// Arg is an index into Args: the value the caller claims the row holds.
	Arg int
	// Force, when set, is an index into Args holding a boolean that drops the
	// guard. It is how `<field>_force` overrides a lock the caller cannot
	// satisfy.
	Force *int
}

// Plan is one storage operation, fully described and free of any storage API.
type Plan struct {
	// ID is the plan's name in calque's own vocabulary: "get", "getBySlug",
	// "add". It is not an identifier in anybody's language.
	ID string

	Op Op

	// Entity is the entity this operates on.
	Entity *schema.Entity

	// By is how the row is found. Nil for OpInsert, which touches no existing
	// row.
	By *Lookup

	// LiveOnly excludes rows carrying an erasure stamp.
	//
	// It is set here, once, for every read of a softly-erasing entity, because
	// "every read path" is a promise no per-call-site code keeps and a target
	// that had to remember it would forget it. A target that does not consume
	// it yet says so in its docs rather than dropping it silently.
	LiveOnly bool

	// Args declares the plan's parameters in order, so a target emits a call
	// with the right arity and a test can assert it.
	Args []Arg

	// Set is what is written, for OpInsert, OpUpdate and OpErase.
	Set []Assign

	// Guard is the optimistic lock, for OpUpdate on a versioned entity.
	Guard *Guard

	// Filters is the listing's arms, for OpList: ref first, then the declared
	// edges in order.
	Filters []Filter

	// Limit says the listing takes a row cap. Always true today; it is a
	// field so the day a schema can say otherwise, the targets already ask.
	Limit bool
}

// Set is every plan for one entity, in emission order: the reads in Keys()
// order, then add, patch, erase, list.
type Set struct {
	Entity *schema.Entity
	Plans  []*Plan
}

// Plan finds a plan by id.
func (s Set) Plan(id string) (*Plan, bool) {
	for _, p := range s.Plans {
		if p.ID == id {
			return p, true
		}
	}
	return nil, false
}

// IDs is every plan id, in emission order — which is what the conformance
// suite's operations check walks against a target's emitted surface.
func (s Set) IDs() []string {
	out := make([]string, len(s.Plans))
	for i, p := range s.Plans {
		out[i] = p.ID
	}
	return out
}
