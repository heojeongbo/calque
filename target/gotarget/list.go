package gotarget

import (
	"fmt"

	"google.golang.org/protobuf/compiler/protogen"

	"github.com/heojeongbo/calque/query"
	"github.com/heojeongbo/calque/schema"
)

// emitList reads the rows the filters match, rendered from the entity's list
// plan.
//
// The shape is the one the consuming deployment hand-wrote five times over --
// the same fifty-line filter loop with different type names -- which is what
// made the word worth adding to the vocabulary. Filter arms are AND-combined;
// a ref arm narrows to any candidate key through the same Pick a get uses,
// and an edge arm narrows through the relation's own predicate, so the
// listing reads exactly like the code it retires.
func (e *emitter) emitList(gf *protogen.GeneratedFile, b *bare, m *protogen.Method) error {
	set, err := query.Derive(b.entity)
	if err != nil {
		return err
	}
	plan, ok := set.Plan("list")
	if !ok {
		return fmt.Errorf("%s declares list and derives no plan for it (this is a calque bug)", b.entity.FullName())
	}

	name := b.entity.Name()
	ctx := gf.QualifiedGoIdent(contextPkg.Ident("Context"))
	in := gf.QualifiedGoIdent(m.Input.GoIdent)
	out := gf.QualifiedGoIdent(m.Output.GoIdent)

	// The filter message and its oneof, read off the request the contract
	// carries: names come from descriptors, never from computation.
	filters := fieldNamed(m.Input, schema.ProtoName("filters"))
	if filters == nil || filters.Message == nil {
		return fmt.Errorf("%s has no filters field (the contract and the schema disagree)", m.Input.Desc.Name())
	}
	filterMsg := filters.Message
	if len(filterMsg.Oneofs) != 1 {
		return fmt.Errorf("%s needs exactly one oneof, because that is where the arms are", filterMsg.Desc.Name())
	}
	oneof := filterMsg.Oneofs[0]
	which := "Which" + oneof.GoName
	casePrefix := filterMsg.GoIdent.GoName + "_"
	caseOf := func(f *protogen.Field) string {
		return gf.QualifiedGoIdent(filterMsg.GoIdent.GoImportPath.Ident(casePrefix + f.GoName + "_case"))
	}
	notSet := gf.QualifiedGoIdent(filterMsg.GoIdent.GoImportPath.Ident(casePrefix + oneof.GoName + "_not_set_case"))

	gf.P("func (s ", name, "ServiceServer) List(ctx ", ctx, ", req *", in, ") (*", out, ", error) {")
	gf.P("\tq := s.Db.", name, ".Query()")
	gf.P("\tfor _, f := range req.GetFilters() {")
	gf.P("\t\tswitch f.", which, "() {")

	for _, fl := range plan.Filters {
		arm := oneofFieldByNumber(oneof, fl.Number)
		if arm == nil {
			return fmt.Errorf("%s has no arm numbered %d, which the schema's list declares", filterMsg.Desc.Name(), fl.Number)
		}
		gf.P("\t\tcase ", caseOf(arm), ":")
		switch fl.Kind {
		case query.FilterRef:
			gf.P("\t\t\tif p, err := ", name, "Pick(f.Get", arm.GoName, "()); err != nil {")
			gf.P("\t\t\t\treturn nil, err")
			gf.P("\t\t\t} else {")
			gf.P("\t\t\t\tq.Where(p)")
			gf.P("\t\t\t}")
		case query.FilterEdge:
			target := fl.Edge.Target().Name()
			has := gf.QualifiedGoIdent(b.entPkg.Ident("Has" + e.backend.EntIdent(fl.Edge) + "With"))
			gf.P("\t\t\tif p, err := ", target, "Pick(f.Get", arm.GoName, "()); err != nil {")
			gf.P("\t\t\t\treturn nil, err")
			gf.P("\t\t\t} else {")
			gf.P("\t\t\t\tq.Where(", has, "(p))")
			gf.P("\t\t\t}")
		}
	}

	gf.P("\t\tcase ", notSet, ":")
	gf.P("\t\t\tcontinue")
	gf.P("\t\tdefault:")
	gf.P("\t\t\treturn nil, ", e.status(gf, "Errorf"), "(", e.code(gf, "Unimplemented"), ", \"unknown kind of filter: %s\", f.", which, "().String())")
	gf.P("\t\t}")
	gf.P("\t}")
	gf.P()
	gf.P("\t", name, "SelectInit(q, req.GetSelect())")
	if plan.Limit {
		gf.P("\tif n := req.GetLimit(); n > 0 {")
		gf.P("\t\tq.Limit(int(n))")
		gf.P("\t}")
	}
	gf.P()
	gf.P("\tvs, err := q.All(ctx)")
	gf.P("\tif err != nil {")
	gf.P("\t\treturn nil, err")
	gf.P("\t}")
	gf.P()
	gf.P("\tres := &", out, "{}")
	gf.P("\titems := make([]*", gf.QualifiedGoIdent(b.shape.msg.GoIdent), ", 0, len(vs))")
	gf.P("\tfor _, v := range vs {")
	gf.P("\t\titems = append(items, v.Proto())")
	gf.P("\t}")
	gf.P("\tres.SetItems(items)")
	gf.P("\treturn res, nil")
	gf.P("}")
	gf.P()
	return nil
}

// oneofFieldByNumber finds an arm by the number the schema's plan carries.
func oneofFieldByNumber(o *protogen.Oneof, number int32) *protogen.Field {
	for _, f := range o.Fields {
		if int32(f.Desc.Number()) == number {
			return f
		}
	}
	return nil
}
