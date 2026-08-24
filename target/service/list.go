package service

import (
	"github.com/heojeongbo/calque/internal/prow"
	"github.com/heojeongbo/calque/query"
)

// The list surface is three messages rendered from the entity's list plan,
// numbered by the schema's own numbers so a hand-written contract being
// replaced keeps its wire shape: a filter arm takes the edge's field number,
// `ref` takes the key's, and the request reserves 3 for paging and 4 for
// ordering -- the same slots the vocabulary itself reserves, each waiting for
// the consumer that needs it.

// emitFilter writes <Entity>Filter: one oneof, one arm per plan filter. Arms
// are AND-combined across the request's repeated field; `ref` narrows to any
// candidate key, which is what makes a listing a superset of a get.
func (t *Target) emitFilter(f *prow.File, e *entity, plan *query.Plan) {
	name := e.def.Name()
	f.Block("message "+name+"Filter", func() {
		f.Block("oneof kind", func() {
			for _, fl := range plan.Filters {
				switch fl.Kind {
				case query.FilterRef:
					f.Field("", name+"Ref", "ref", fl.Number)
				case query.FilterEdge:
					f.Field("", fl.Edge.Target().Name()+"Ref", string(fl.Edge.Name()), fl.Number)
				}
			}
		})
	})
}

// emitListRequest writes <Entity>ListRequest. `limit` ships from day one --
// it is trivially consumed and a listing with no cap is a poor default -- and
// is implicit-presence on purpose: zero means unlimited, and a caller should
// not need a companion field to say nothing.
func (t *Target) emitListRequest(f *prow.File, e *entity, plan *query.Plan) {
	name := e.def.Name()
	f.Block("message "+name+"ListRequest", func() {
		f.Field("repeated", name+"Filter", "filters", 1)
		f.Field("", name+"Select", "select", 2)
		f.P("reserved 3, 4;")
		if plan.Limit {
			f.Field("", "uint64", "limit", 5, "features.field_presence = IMPLICIT")
		}
	})
}

func (t *Target) emitListResponse(f *prow.File, e *entity) {
	name := e.def.Name()
	f.Block("message "+name+"ListResponse", func() {
		f.Field("repeated", name, "items", 1)
	})
}
