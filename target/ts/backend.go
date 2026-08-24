package ts

import (
	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/schema"
)

// StoreBackend is what the ts target asks of a backend.
//
// It lives here rather than in gen because the answers are TypeScript
// expressions -- the pattern docs/architecture.md sanctions for store-specific
// questions, given a name now that two backends answer it. The target owns the
// control flow of a generated method (the case labels, the guards, the error
// arms) and the request-side spellings, because those come from the proto
// contract; the backend owns everything that is about the store -- how its
// schema is declared, how a row is found, and how a prop is spelled inside a
// query.
//
// The runtime module a backend names must export the six symbols generated
// code imports: TableBase, DbOf, EntityOf, ValueOf, Key, and uuid. That
// contract is the target's, not any store's: it is what lets nineteen
// generated tables read the same whatever is underneath them.
type StoreBackend interface {
	gen.Backend

	// DefaultRuntime is the npm module generated code imports when ts.runtime
	// is not set -- "@heojeongbo/calque-dexie" for the store the predecessor
	// used, a sibling package for any other.
	DefaultRuntime() string

	// SchemaExpr is the TypeScript expression exported as the entity's Schema
	// constant: whatever the runtime adapter needs handed to the store on
	// open. Dexie answers its stores() mini-DSL as a quoted string; a store
	// with a structured schema answers a literal.
	SchemaExpr(e *schema.Entity) (string, error)

	// GetExpr is the call that reads one row by primary key, over a variable
	// holding the already-encoded key value.
	GetExpr(e *schema.Entity, key string) (string, error)

	// WhereExpr is the call that reads one row by a secondary candidate key,
	// over a variable holding a query object whose property names came from
	// QueryPath and whose values are already encoded.
	WhereExpr(e *schema.Entity, query string) (string, error)

	// QueryPath is how the store spells a prop inside a query object. It is
	// the store's answer, not the schema's: a store that reaches into nested
	// objects says "tenant.id" where one that flattens says something else.
	QueryPath(p schema.Prop) (string, error)
}

// Mismatcher is optional: a backend whose compatibility mode declares indexes
// under a name no row carries reports which, so the run can say so. Only
// dexie's compat mode has anything to answer; a backend with nothing to
// report should not have to say so.
type Mismatcher interface {
	Mismatches(e *schema.Entity) []schema.Prop
}
