package ts

import (
	"fmt"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/heojeongbo/calque/internal/tsw"
	"github.com/heojeongbo/calque/query"
	"github.com/heojeongbo/calque/schema"
)

// The write methods render their plans deeply, unlike get, which had bytes to
// reproduce: every parameter comes from Plan.Args, every written value from
// Plan.Set, and the guard from Plan.Guard. This is conformance item 2 closing
// -- the operations a table has are the operations the schema declared, and
// `implements Partial<...>` stops being a license to skip them.
//
// The style is calque's own rather than the predecessor's, because the
// predecessor never emitted these: async methods that throw this._err, where
// get returns Promise.reject to stay byte-identical with history.

// writable says which write plans have a vocabulary-shaped contract to be
// emitted against, and warns about the ones that do not.
//
// The schema declares the operations; the contract carries the request
// messages. A generated contract always agrees, but a hand-written one may
// take its own shapes -- apptest's Add takes the entity itself -- and a method
// emitted against a message that is not there would not compile. Those are
// left to the hand-written client that already serves them, and the warning
// says so; a contract mismatch is a fact about the schema tree, not a reason
// to emit nothing at all.
type writable struct {
	add, patch, erase bool
}

func writePlans(g interface{ Warnf(string, ...any) }, e *entity, set query.Set) writable {
	var w writable
	if e.service == nil {
		return w
	}
	check := func(id, method, want string) bool {
		if _, ok := set.Plan(id); !ok {
			return false
		}
		m := e.service.Methods().ByName(protoreflect.Name(method))
		if m == nil {
			g.Warnf("%s: the schema declares %s and the service has no %s; the method is not emitted",
				e.def.FullName(), id, method)
			return false
		}
		if string(m.Input().Name()) != want {
			g.Warnf("%s: %s takes %s where the vocabulary shape is %s; a hand-shaped contract keeps its hand-written client, and the method is not emitted",
				e.def.FullName(), method, m.Input().Name(), want)
			return false
		}
		return true
	}
	name := e.def.Name()
	w.add = check("add", "Add", name+"AddRequest")
	w.patch = check("patch", "Patch", name+"PatchRequest")
	w.erase = check("erase", "Erase", name+"Ref")
	if _, ok := set.Plan("list"); ok {
		// Named on every build, because a silent gap is the predecessor's
		// pattern: the client gains the list query descriptor, the table gains
		// nothing, and what a browser store's listing should mean is a
		// decision this target has not made yet.
		g.Warnf("%s: the schema declares list; the ts table does not emit it yet, and the client's list descriptor still works",
			e.def.FullName())
	}
	return w
}

// stampsClock reports whether any emitted write stamps the store's clock, so
// emitEntity knows to import timestampFromDate.
func stampsClock(set query.Set, w writable) bool {
	for _, p := range set.Plans {
		emitted := (p.ID == "add" && w.add) || (p.ID == "patch" && w.patch) || (p.ID == "erase" && w.erase)
		if !emitted {
			continue
		}
		for _, a := range p.Set {
			if a.Now {
				return true
			}
		}
	}
	return false
}

// emitBy writes the private resolver patch and erase share: a Ref's oneof arm
// to what the store finds a row by, one arm per candidate key, rendered in the
// write methods' style rather than get's frozen one.
// The index-signature spelling here and below is deliberate: `Record<string,
// unknown>` reads better and is what one would write by hand, but the emitted
// file imports the entity type by its own name -- and an entity CAN be called
// `Record`. cove has one. The import shadows the global utility type and the
// file stops compiling with "Type 'Record' is not generic". An anonymous index
// signature cannot be shadowed by anything.
//
// The same hazard exists for any built-in an entity might be named after --
// `Partial`, `Promise`, `Omit`. Those are not emitted in a position an entity
// name can reach today; if one ever is, it needs the same treatment.
func (t *Target) emitBy(f *tsw.File, b StoreBackend, e *entity, name string) error {
	def := e.def
	key := def.Key()

	f.P("\t_by(key: NonNullable<MessageInitShape<typeof ", name, `RefSchema>["`, e.keyProp, `"]>): Key | { [k: string]: unknown } {`)
	f.P("\t\tswitch(key.case) {")

	// The arms are the candidate keys themselves, not the read plans: a row
	// is named the same way whether the schema declares get or not, and a
	// patch on a get-less entity still has to resolve its Ref.
	elems := []schema.Elem{schema.Elem(key)}
	for _, cand := range def.Keys() {
		if cand != schema.Elem(key) {
			elems = append(elems, cand)
		}
	}
	for _, elem := range elems {
		label, ok := caseLabel(e.ref, elem)
		if !ok {
			label = defaultLabel(elem)
		}
		f.P(`			case "`, label, `": {`)
		if elem == schema.Elem(key) {
			k, err := enc(b, key, "key.value")
			if err != nil {
				return err
			}
			f.P("\t\t\t\tconst k = ", k, ";")
			f.P(`				if(k === undefined) throw this._err("invalid key", Code.InvalidArgument);`)
			f.P("\t\t\t\treturn k;")
		} else if err := t.emitByCase(f, b, e, elem); err != nil {
			return err
		}
		f.P("\t\t\t}")
	}

	f.P("\t\t\tdefault:")
	f.P("\t\t\t\tthrow this._err(`unknown key: ${key.case}`, Code.InvalidArgument);")
	f.P("\t\t}")
	f.P("\t}")
	return nil
}

func (t *Target) emitByCase(f *tsw.File, b StoreBackend, e *entity, elem schema.Elem) error {
	_, err := schema.VisitElem[struct{}](elem, &byCaseVisitor{f: f, b: b, e: e})
	return err
}

// byCaseVisitor writes one _by arm: the same query objects the get cases
// build, returned instead of queried.
type byCaseVisitor struct {
	f *tsw.File
	b StoreBackend
	e *entity
}

func (v *byCaseVisitor) VisitField(field *schema.Field) (struct{}, error) {
	path, err := v.b.QueryPath(field)
	if err != nil {
		return struct{}{}, fmt.Errorf("ts: %s: %w", field.Name(), err)
	}
	k, err := enc(v.b, field, "key.value")
	if err != nil {
		return struct{}{}, err
	}
	v.f.P("\t\t\t\treturn { ", queryKey(path, true), ": ", k, " };")
	return struct{}{}, nil
}

func (v *byCaseVisitor) VisitEdge(edge *schema.Edge) (struct{}, error) {
	tk := targetKey(edge)
	if tk == nil {
		return struct{}{}, fmt.Errorf("ts: %s points at an entity with no key", edge.Name())
	}
	path, err := v.b.QueryPath(edge)
	if err != nil {
		return struct{}{}, fmt.Errorf("ts: %s: %w", edge.Name(), err)
	}
	tp := v.e.targetKeyProp(edge)
	val, err := enc(v.b, edge, "v?."+tp+"?.value")
	if err != nil {
		return struct{}{}, err
	}
	v.f.P("\t\t\t\tconst v = key.value;")
	v.f.P("\t\t\t\tif(v?.", tp, `?.case !== "`, tk.Names().Value, `") throw this._err("composite query with non-keyed field not supported", Code.Unimplemented);`)
	v.f.P("\t\t\t\treturn { ", queryKey(path, true), ": ", val, " };")
	return struct{}{}, nil
}

func (v *byCaseVisitor) VisitIndex(idx *schema.Index) (struct{}, error) {
	v.f.P("\t\t\t\tconst v = key.value;")
	for _, p := range idx.Props() {
		edge, isEdge := p.(*schema.Edge)
		if !isEdge {
			continue
		}
		tk := targetKey(edge)
		if tk == nil {
			return struct{}{}, fmt.Errorf("ts: %s points at an entity with no key", edge.Name())
		}
		v.f.P("\t\t\t\tif(v.", edge.Names().Value, "?.", v.e.targetKeyProp(edge), `?.case !== "`, tk.Names().Value, `") throw this._err("composite query with non-keyed field not supported", Code.Unimplemented);`)
	}
	v.f.P("\t\t\t\treturn {")
	for _, p := range idx.Props() {
		path, err := v.b.QueryPath(p)
		if err != nil {
			return struct{}{}, fmt.Errorf("ts: {indexes}(%s): %w", idx.Name(), err)
		}
		switch m := p.(type) {
		case *schema.Field:
			v.f.P("\t\t\t\t\t", queryKey(path, true), ": v.", m.Names().Value, ",")
		case *schema.Edge:
			val, err := enc(v.b, m, "v."+string(m.Names().Value)+"?."+v.e.targetKeyProp(m)+"?.value")
			if err != nil {
				return struct{}{}, err
			}
			v.f.P("\t\t\t\t\t", queryKey(path, true), ": ", val, ",")
		}
	}
	v.f.P("\t\t\t\t};")
	return struct{}{}, nil
}

// emitAdd renders the insert plan: one value read per Arg, one write per
// Assign, the key generated when the caller sent none.
//
// The request is normalized through create() first, and presence is asked
// with isFieldSet rather than an undefined test: on a *created* message,
// edition-2023 explicit presence puts every unset scalar's zero value on the
// prototype chain, so `req.x !== undefined` answers true for fields the
// caller never sent. A plain init object and a created message both pass
// through create() into the one shape isFieldSet answers for.
func (t *Target) emitAdd(f *tsw.File, e *entity, name string, set query.Set) error {
	plan, ok := set.Plan("add")
	if !ok {
		return nil
	}
	def := e.def
	key := def.Key()
	reqSchema := name + "AddRequestSchema"

	f.P("\tasync add(req: MessageInitShape<typeof ", reqSchema, ">): Promise<", name, "> {")
	f.P("\t\treq = create(", reqSchema, ", req);")
	f.P("\t\tconst w: { [k: string]: unknown } = {};")

	for _, a := range plan.Set {
		switch {
		case a.Now:
			// The version is the server's to stamp; a new row starts current.
			f.P("\t\tw.", a.Prop.Names().Value, " = timestampFromDate(new Date());")
		case a.Arg != nil:
			arg := plan.Args[*a.Arg]
			if a.Prop == schema.Prop(key) {
				// A caller that sent no key gets one made here -- v4, matching
				// the Go target's choice, so the two sides mint the same kind
				// of name.
				f.P("\t\tw.", arg.Name, " = isFieldSet(req, ", reqSchema, ".field.", arg.Name, ") ? req.", arg.Name, " : uuid.str_u8(crypto.randomUUID());")
				continue
			}
			if edge, isEdge := a.Prop.(*schema.Edge); isEdge {
				if err := t.emitEdgeInit(f, e, edge, arg, reqSchema); err != nil {
					return err
				}
				continue
			}
			f.P("\t\tif(isFieldSet(req, ", reqSchema, ".field.", arg.Name, ")) w.", arg.Name, " = req.", arg.Name, ";")
		}
	}

	f.P("\t\tconst v = create(", name, "Schema, w as MessageInitShape<Desc>);")
	f.P("\t\tawait this._insert(v);")
	f.P("\t\treturn v;")
	f.P("\t}")
	return nil
}

// emitEdgeInit writes one edge from its request ref: the target's key under
// the edge's name, which is the reference an edge is stored as. Only the
// primary-key arm resolves -- naming a row by anything else here would mean a
// lookup inside a write, which is a different operation.
//
// A required edge that was not sent is refused with InvalidArgument, which is
// the Go target's answer to the same request; skipping it would insert a row
// whose relation quietly does not exist.
func (t *Target) emitEdgeInit(f *tsw.File, e *entity, edge *schema.Edge, arg query.Arg, reqSchema string) error {
	tk := targetKey(edge)
	if tk == nil {
		return fmt.Errorf("ts: %s points at an entity with no key", edge.Name())
	}
	tp := e.targetKeyProp(edge)
	if !arg.Optional {
		f.P("\t\tif(!isFieldSet(req, ", reqSchema, ".field.", arg.Name, `)) throw this._err("`, arg.Name, ` required", Code.InvalidArgument);`)
		f.P("\t\tif(req.", arg.Name, "?.", tp, `?.case !== "`, tk.Names().Value, `") throw this._err("`, arg.Name, `: only a primary-key ref is supported", Code.Unimplemented);`)
		f.P("\t\tw.", arg.Name, " = { ", tk.Names().Value, ": req.", arg.Name, ".", tp, ".value };")
		return nil
	}
	f.P("\t\tif(isFieldSet(req, ", reqSchema, ".field.", arg.Name, ")) {")
	f.P("\t\t\tif(req.", arg.Name, "?.", tp, `?.case !== "`, tk.Names().Value, `") throw this._err("`, arg.Name, `: only a primary-key ref is supported", Code.Unimplemented);`)
	f.P("\t\t\tw.", arg.Name, " = { ", tk.Names().Value, ": req.", arg.Name, ".", tp, ".value };")
	f.P("\t\t}")
	return nil
}

// emitPatch renders the update plan: the row named by the request's Ref, the
// guard held inside the write, one conditional assign per Arg, and the null
// companions that let a caller clear rather than zero.
//
// The request normalizes through create() and presence is isFieldSet, for the
// same prototype-chain reason add's docs give. The assigns build a fresh init
// from a spread of the hydrated value rather than mutating it: create() hands
// back anything that already carries the schema's $typeName unchanged, so a
// mutated message would smuggle a plain-object edge past it and die later in
// clone() with an error naming nobody's actual mistake.
func (t *Target) emitPatch(f *tsw.File, e *entity, name string, set query.Set) error {
	plan, ok := set.Plan("patch")
	if !ok {
		return nil
	}
	reqSchema := name + "PatchRequestSchema"

	f.P("\tasync patch(req: MessageInitShape<typeof ", reqSchema, ">): Promise<", name, "> {")
	f.P("\t\treq = create(", reqSchema, ", req);")
	f.P("\t\tconst key = req.ref?.", e.keyProp, ";")
	f.P(`		if(key === undefined) throw this._err("key undefined", Code.InvalidArgument);`)
	f.P("\t\treturn this._update(this._by(key), u => {")

	if g := plan.Guard; g != nil {
		force := plan.Args[*g.Force].Name
		version := plan.Args[g.Arg].Name
		f.P("\t\t\tif(!req.", force, ") {")
		f.P("\t\t\t\tif(!isFieldSet(req, ", reqSchema, ".field.", version, `)) throw this._err("`, version, ` undefined", Code.InvalidArgument);`)
		f.P("\t\t\t\tif(this._compare(u, req as unknown as EntityOf<Desc>) !== 0) throw this._err(\"version mismatch\", Code.FailedPrecondition);")
		f.P("\t\t\t}")
	}
	f.P("\t\t\tconst w = { ...u } as { [k: string]: unknown };")
	f.P("\t\t\tdelete w.$typeName;")
	f.P("\t\t\tdelete w.$unknown;")

	// A prop's clear companion renders beside its own assign, as if/else, so
	// the two can never both apply.
	cleared := map[string]string{}
	for _, a := range plan.Set {
		if a.Clear {
			cleared[string(a.Prop.Names().Value)] = plan.Args[*a.Arg].Name
		}
	}

	for _, a := range plan.Set {
		switch {
		case a.Now:
			f.P("\t\t\tw.", a.Prop.Names().Value, " = timestampFromDate(new Date());")
		case a.Clear:
			// Rendered beside its prop's assign below.
		case a.Arg != nil:
			arg := plan.Args[*a.Arg]
			null, nullable := cleared[string(a.Prop.Names().Value)]
			if edge, isEdge := a.Prop.(*schema.Edge); isEdge {
				tk := targetKey(edge)
				if tk == nil {
					return fmt.Errorf("ts: %s points at an entity with no key", edge.Name())
				}
				tp := e.targetKeyProp(edge)
				if nullable {
					f.P("\t\t\tif(req.", null, ") w.", a.Prop.Names().Value, " = undefined;")
					f.P("\t\t\telse if(isFieldSet(req, ", reqSchema, ".field.", arg.Name, ")) {")
				} else {
					f.P("\t\t\tif(isFieldSet(req, ", reqSchema, ".field.", arg.Name, ")) {")
				}
				f.P("\t\t\t\tif(req.", arg.Name, "?.", tp, `?.case !== "`, tk.Names().Value, `") throw this._err("`, arg.Name, `: only a primary-key ref is supported", Code.Unimplemented);`)
				f.P("\t\t\t\tw.", arg.Name, " = { ", tk.Names().Value, ": req.", arg.Name, ".", tp, ".value };")
				f.P("\t\t\t}")
				continue
			}
			if nullable {
				f.P("\t\t\tif(req.", null, ") w.", a.Prop.Names().Value, " = undefined;")
				f.P("\t\t\telse if(isFieldSet(req, ", reqSchema, ".field.", arg.Name, ")) w.", a.Prop.Names().Value, " = req.", arg.Name, ";")
				continue
			}
			f.P("\t\t\tif(isFieldSet(req, ", reqSchema, ".field.", arg.Name, ")) w.", a.Prop.Names().Value, " = req.", arg.Name, ";")
		}
	}

	f.P("\t\t\treturn create(", e.def.Name(), "Schema, w as MessageInitShape<Desc>);")
	f.P("\t\t});")
	f.P("\t}")
	return nil
}

// emitErase renders the erase plan: a stamp for an entity that erases softly,
// a removal for one that does not, and Empty back either way because that is
// what the contract answers.
func (t *Target) emitErase(f *tsw.File, e *entity, name string, set query.Set) error {
	plan, ok := set.Plan("erase")
	if !ok {
		return nil
	}
	reqSchema := name + "RefSchema"

	f.P("\tasync erase(req: MessageInitShape<typeof ", reqSchema, ">): Promise<Empty> {")
	f.P("\t\treq = create(", reqSchema, ", req);")
	f.P("\t\tconst key = req.", e.keyProp, ";")
	f.P(`		if(key === undefined) throw this._err("key undefined", Code.InvalidArgument);`)

	if plan.Op == query.OpErase {
		f.P("\t\tawait this._update(this._by(key), u => {")
		f.P("\t\t\tconst w = { ...u } as { [k: string]: unknown };")
		f.P("\t\t\tdelete w.$typeName;")
		f.P("\t\t\tdelete w.$unknown;")
		for _, a := range plan.Set {
			f.P("\t\t\tw.", a.Prop.Names().Value, " = timestampFromDate(new Date());")
		}
		f.P("\t\t\treturn create(", e.def.Name(), "Schema, w as MessageInitShape<Desc>);")
		f.P("\t\t});")
	} else {
		f.P("\t\tawait this._delete(this._by(key));")
	}
	f.P("\t\treturn create(EmptySchema);")
	f.P("\t}")
	return nil
}
