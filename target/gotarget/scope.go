package gotarget

import (
	"fmt"
	"path"
	"strings"

	"google.golang.org/protobuf/compiler/protogen"

	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/schema"
)

var errorsPkg = protogen.GoImportPath("errors")

// scopeBasis is the entity every other one is narrowed against, or nil when
// this schema does not narrow at all.
//
// Build has already refused a schema with more than one basis, and refused a
// schema that declares narrowing anywhere without naming one, so finding the
// first is finding the only.
func (e *emitter) scopeBasis() *schema.Entity {
	for _, en := range e.gen.Sources() {
		if en.IsScopeBasis() {
			return en
		}
	}
	return nil
}

// scopeMethod is the name of the one method the application implements.
func scopeMethod(basis *schema.Entity) string { return basis.Name() + "Scope" }

// emitScopeContract writes scope.g.go: the one question the application is
// asked, and nothing else.
//
// One method, not one per entity. That is what declaring the path buys: the
// schema already says how a Run reaches a Tenant, so the application does not
// get asked thirteen times what it can answer once, and an entity added next
// month arrives with its narrowing already derived instead of with a method
// somebody has to remember to write.
//
// It is an interface rather than a func so that an implementation can carry
// state -- a request's identity, a cache -- without every call site threading
// it.
func (e *emitter) emitScopeContract(dir string, basis *schema.Entity) error {
	f, ok := e.file(basis)
	if !ok {
		return fmt.Errorf("go: %s: no protogen file", basis.FullName())
	}
	root := protogen.GoImportPath(path.Join(string(f.GoImportPath), e.target.opts.EntDir))
	predPkg := protogen.GoImportPath(path.Join(string(root), "predicate"))

	gf := e.pg.NewGeneratedFile(dir+"/scope.g.go", protogen.GoImportPath(dir))
	gen.Preamble(gf, e.target.opts.Header, "")
	gf.P()
	gf.P("package ", lastSegment(dir))
	gf.P()

	ctx := gf.QualifiedGoIdent(contextPkg.Ident("Context"))
	pred := gf.QualifiedGoIdent(predPkg.Ident(basis.Name()))

	gf.P("// Scope is the one question this schema asks the application: which")
	gf.P("// ", basis.Name(), " rows the caller may see.")
	gf.P("//")
	gf.P("// Every other entity's narrowing is derived from it by the path its")
	gf.P("// schema declares, so this is the only predicate anybody writes by hand.")
	gf.P("//")
	gf.P("// Returning a nil predicate means this caller is narrowed by nothing. It")
	gf.P("// is not the same as an empty scope: a caller who may see no rows at all")
	gf.P("// is a predicate that matches none, and saying that is the implementation's")
	gf.P("// job. A nil is read as \"do not narrow\", which is the answer a superuser")
	gf.P("// wants and the answer a bug also produces, so implement it deliberately.")
	gf.P("type Scope interface {")
	gf.P("\t", scopeMethod(basis), "(ctx ", ctx, ") (", pred, ", error)")
	gf.P("}")
	gf.P()

	gf.P("// Unscoped narrows nothing, for the reads that genuinely precede or")
	gf.P("// produce the answer: the deployment writing to itself before anybody")
	gf.P("// exists, the resolver that authenticates the caller the scope is about.")
	gf.P("//")
	gf.P("// It is a type rather than a nil because running without a wall should be")
	gf.P("// something somebody wrote down. A missing scope is a wiring mistake and")
	gf.P("// answers ErrNoScope; this is how you say you meant it.")
	gf.P("type Unscoped struct{}")
	gf.P()
	gf.P("func (Unscoped) ", scopeMethod(basis), "(", ctx, ") (", pred, ", error) { return nil, nil }")
	gf.P()

	errorsNew := gf.QualifiedGoIdent(errorsPkg.Ident("New"))
	gf.P("// ErrNoScope is what a read answers when its server was built without a")
	gf.P("// scope at all.")
	gf.P("//")
	gf.P("// The constructors take one as a parameter, so the only way here is a")
	gf.P("// composite literal that named Db and stopped. That used to be a server")
	gf.P("// with no wall and no complaint; it is now a server that refuses to read.")
	gf.P("// Failing closed is the only safe direction: the alternative returns rows.")
	gf.P("var ErrNoScope = ", errorsNew, "(\"server built without a scope: pass one, or Unscoped{} to mean it\")")
	return nil
}

// emitScoped writes one entity's half of the wall.
//
// The signature takes the Scope rather than reading it off a receiver so that
// hand-written code -- the queries a generator does not write -- can narrow
// with the same function the generated ones use. A wall that only the
// generated reads honour is a wall with a door in it.
func (e *emitter) emitScoped(gf *protogen.GeneratedFile, b *bare, basis *schema.Entity) error {
	name := b.entity.Name()
	if !b.entity.IsScoped() {
		// Say it in the output too. Somebody reading the generated server to
		// find out whether a read is walled should not have to go back to the
		// schema to learn that the answer is deliberate.
		if b.entity.IsScopedElsewhere() {
			gf.P("// ", name, " is narrowed by the application, not here: its schema says")
			gf.P("// `scope: {elsewhere: true}` because the path cannot be written as edges.")
			gf.P("// There is no ", name, "Scoped, and the reads below do not narrow.")
			gf.P()
		}
		return nil
	}
	ctx := gf.QualifiedGoIdent(contextPkg.Ident("Context"))
	pred := gf.QualifiedGoIdent(b.predPkg.Ident(name))

	gf.P("// ", name, "Scoped is the predicate that narrows a read of ", name, ",")
	if b.entity.IsScopeBasis() {
		gf.P("// which is the basis: the scope applies to it directly.")
	} else {
		gf.P("// derived from the path its schema declares.")
	}
	gf.P("//")
	gf.P("// A missing scope is refused rather than treated as no narrowing: the")
	gf.P("// constructors take one, so a nil here means a composite literal skipped")
	gf.P("// it, and a read that quietly widens is the failure this whole annotation")
	gf.P("// exists to prevent. Say Unscoped{} to mean it.")
	gf.P("func ", name, "Scoped(ctx ", ctx, ", sc Scope) (", pred, ", error) {")
	gf.P("\tif sc == nil {")
	gf.P("\t\treturn nil, ErrNoScope")
	gf.P("\t}")
	gf.P("\tp, err := sc.", scopeMethod(basis), "(ctx)")
	gf.P("\tif err != nil {")
	gf.P("\t\treturn nil, err")
	gf.P("\t}")
	gf.P("\tif p == nil {")
	gf.P("\t\treturn nil, nil")
	gf.P("\t}")

	// The path is walked from the far end back, because each hop wraps the
	// predicate the next one produced: reaching a Tenant through a Robot is
	// HasRobotWith(HasTenantWith(p)), and the innermost call is the last hop.
	expr, err := e.scopeExpr(gf, b.entity, "p")
	if err != nil {
		return err
	}
	gf.P("\treturn ", expr, ", nil")
	gf.P("}")
	gf.P()
	return nil
}

// scopeExpr lifts the basis predicate through the entity's declared path.
func (e *emitter) scopeExpr(gf *protogen.GeneratedFile, en *schema.Entity, inner string) (string, error) {
	hops := en.ScopePath()
	expr := inner
	for i := len(hops) - 1; i >= 0; i-- {
		hop := hops[i]
		// The Has<Edge>With lives in the ent package of the entity that holds
		// the edge, which is this hop's source rather than its target.
		from := hop.Entity()
		f, ok := e.file(from)
		if !ok {
			return "", fmt.Errorf("go: %s: no protogen file", from.FullName())
		}
		root := path.Join(string(f.GoImportPath), e.target.opts.EntDir)
		entPkg := protogen.GoImportPath(path.Join(root, strings.ToLower(from.Name())))
		has := gf.QualifiedGoIdent(entPkg.Ident("Has" + e.backend.EntIdent(hop) + "With"))
		expr = has + "(" + expr + ")"
	}
	return expr, nil
}

// emitNarrow writes the two lines every generated read shares: ask for this
// entity's predicate, and add it if there is one.
//
// It is emitted at the point the query already exists, so it composes with
// whatever the request asked for rather than replacing it -- a scope is an
// extra condition on a read, never the read's only condition.
func (e *emitter) emitNarrow(gf *protogen.GeneratedFile, b *bare, recv, indent string) {
	if !b.entity.IsScoped() {
		return
	}
	name := b.entity.Name()
	gf.P(indent, "if p, err := ", name, "Scoped(ctx, s.Scope); err != nil {")
	gf.P(indent, "\treturn nil, err")
	gf.P(indent, "} else if p != nil {")
	gf.P(indent, "\t", recv, ".Where(p)")
	gf.P(indent, "}")
}
