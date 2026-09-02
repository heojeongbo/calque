package schema

import "fmt"

// ListSpec is the list operation's declaration: which edges a listing may
// narrow by, named by both name and number under the same loud-rename
// contract Index.refs holds. A zero ListSpec means the entity declared no
// filters, which for a listed entity is legal — a listing filtered only by
// its own ref.
type ListSpec struct {
	Filters []Ref
}

// ListFilters is the edges a listing narrows by, in declaration order.
// Resolved by Build; empty when the entity declares no list or no filters.
func (e *Entity) ListFilters() []*Edge { return e.listFilters }

// resolveList resolves the declared filters against the entity's edges.
//
// Only an edge can be a filter in this vocabulary version: narrowing by a
// relation is what every measured hand-written List does with the same shape,
// where narrowing by a scalar comes in several shapes — equality, set
// membership, an interval — that deserve their own words rather than one
// guessed meaning. A field ref is refused saying so.
func resolveList(e *Entity, diags *Diagnostics) {
	// The message, for the same reason indexes point there: filters are
	// declared in (orm.message).
	at := diags.At(e.FullName()).For(e.Source())

	if len(e.spec.List.Filters) > 0 && !e.spec.Rpc.Has(OpList) {
		at.Hintf("{rpc}(list)",
			"filters are declared and list is disabled",
			"remove `disabled: true`, or the filters")
		return
	}

	e.listFilters = nil
	seen := map[int32]int{}
	for n, ref := range e.spec.List.Filters {
		where := fmt.Sprintf("{rpc}(list).filters[%d]", n)

		if prev, dup := seen[ref.Number]; dup {
			at.Addf(where, "%s is already filters[%d]; a duplicate arm would make the generated oneof invalid", ref.Name, prev)
			continue
		}
		seen[ref.Number] = n

		p, ok := e.Prop(ref.Name)
		if !ok {
			at.Addf(where, "no prop named %s", ref.Name)
			continue
		}
		if p.Number() != ref.Number {
			at.Hintf(where,
				fmt.Sprintf("%s is field %d, not %d", ref.Name, p.Number(), ref.Number),
				"a ref names a prop by name and number, so that renaming or renumbering one is loud rather than silent")
			continue
		}
		edge, isEdge := p.(*Edge)
		if !isEdge {
			at.Hintf(where,
				fmt.Sprintf("%s is a field, and a filter narrows by an edge", ref.Name),
				"filtering by a scalar needs words this vocabulary does not have yet -- equality, a set, an interval -- and they land with the consumer that reads them")
			continue
		}
		e.listFilters = append(e.listFilters, edge)
	}
}
