package ts

import (
	"fmt"
	"strings"

	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/internal/tsw"
	"github.com/heojeongbo/calque/query"
	"github.com/heojeongbo/calque/schema"
)

// emitEntity writes <entity>.db.g.ts.
//
// Every method on the emitted table renders a plan from query.Derive: which
// operations exist is the schema's decision, made once in the core, so this
// target cannot quietly emit fewer of them than the contract declares --
// which is exactly what its predecessor did, and what conformance item 2 is
// about.
func (t *Target) emitEntity(g *gen.Generator, b StoreBackend, e *entity, runtime string) ([]byte, error) {
	def := e.def
	name := def.Name()
	desc := name + "Schema"

	set, err := query.Derive(def)
	if err != nil {
		return nil, fmt.Errorf("ts: %s: %w", def.FullName(), err)
	}
	w := writePlans(g, e, set)

	stores, err := b.SchemaExpr(def)
	if err != nil {
		return nil, fmt.Errorf("ts: %s: %w", def.FullName(), err)
	}

	f := tsw.New()
	gen.Preamble(f, t.opts.Header, "")
	f.P()

	hasWrites := w.add || w.patch || w.erase

	// The first import group ends each line in a semicolon and the second does
	// not. That is what the predecessor emits, and the diff is byte-for-byte;
	// the wkt line and isFieldSet are calque's own, for the tables that write.
	if hasWrites {
		f.P(`import { create, isFieldSet, type MessageInitShape } from "@bufbuild/protobuf";`)
	} else {
		f.P(`import { create, type MessageInitShape } from "@bufbuild/protobuf";`)
	}
	if wkt := wktImports(set, w); wkt != "" {
		f.P(`import { `, wkt, ` } from "@bufbuild/protobuf/wkt";`)
	}
	f.P(`import { Code } from "@connectrpc/connect";`)
	f.P(`import type { DbOf, EntityOf, Key, ValueOf } from "`, runtime, `";`)
	f.P(`import { TableBase, uuid } from "`, runtime, `";`)
	f.P()
	f.P(`import type { `, name, `ServiceClient } from "./client.g`, t.opts.ImportExtension, `"`)
	f.P(`import { type `, name, `, `, desc, ` } from "`, e.module(), t.opts.ImportExtension, `"`)
	if svc := svcImports(name, set, w); svc != "" {
		// A value import once anything writes: create() and isFieldSet read
		// the schemas at run time, where get alone only names their types.
		kind := "import type { "
		if hasWrites {
			kind = "import { "
		}
		f.P(kind, svc, ` } from "`, e.serviceModule(), t.opts.ImportExtension, `"`)
	}
	f.P()

	f.P(`type Desc = typeof `, desc)
	f.P(`export type Db = DbOf<Desc>`)
	f.P()

	f.P(`export const TableName = "`, def.FullName(), `";`)
	f.P(`export const Schema = `, stores, ` as const;`)
	f.P()

	f.P(`export class TableService extends TableBase<Desc> implements Partial<`, name, `ServiceClient> {`)
	f.P("\tconstructor(db: Db) {")
	f.P("\t\tsuper(db, ", desc, ");")
	f.P("\t}")
	f.P()

	if err := t.emitDehydrate(f, b, def, name); err != nil {
		return nil, err
	}
	if err := t.emitHydrate(f, b, def, name); err != nil {
		return nil, err
	}
	t.emitVersioned(f, def)

	if err := t.emitGet(f, b, e, name, set); err != nil {
		return nil, err
	}

	if w.patch || w.erase {
		f.P()
		if err := t.emitBy(f, b, e, name); err != nil {
			return nil, err
		}
	}
	if w.add {
		f.P()
		if err := t.emitAdd(f, e, name, set); err != nil {
			return nil, err
		}
	}
	if w.patch {
		f.P()
		if err := t.emitPatch(f, e, name, set); err != nil {
			return nil, err
		}
	}
	if w.erase {
		f.P()
		if err := t.emitErase(f, e, name, set); err != nil {
			return nil, err
		}
	}

	f.P(`}`)
	return f.Bytes(), nil
}

// wktImports is the well-known-type symbols the emitted writes need: the
// clock stamp for a version or an erasure, Empty for what erase answers.
func wktImports(set query.Set, w writable) string {
	var out string
	if w.erase {
		out = "type Empty, EmptySchema"
	}
	if stampsClock(set, w) {
		if out != "" {
			out += ", "
		}
		out += "timestampFromDate"
	}
	return out
}

// svcImports is the request schemas the emitted methods read, in the order
// the contract file declares nothing about and this target keeps stable.
func svcImports(name string, set query.Set, w writable) string {
	var out []string
	if w.add {
		out = append(out, name+"AddRequestSchema")
	}
	if len(readPlans(set)) > 0 {
		out = append(out, name+"GetRequestSchema")
	}
	if w.patch {
		out = append(out, name+"PatchRequestSchema")
	}
	if w.patch || w.erase {
		out = append(out, name+"RefSchema")
	}
	return strings.Join(out, ", ")
}

// readPlans is the set's OpGet plans, primary lookup first.
//
// The primary comes first whatever its field number, because that is the
// order the emitted switch has always had; the rest keep Keys() order, which
// is how the plans arrive.
func readPlans(set query.Set) []*query.Plan {
	var primary *query.Plan
	var rest []*query.Plan
	for _, p := range set.Plans {
		if p.Op != query.OpGet {
			continue
		}
		if p.By != nil && p.By.Kind == query.LookupPrimary {
			primary = p
			continue
		}
		rest = append(rest, p)
	}
	if primary == nil {
		return rest
	}
	return append([]*query.Plan{primary}, rest...)
}

// planElem finds the candidate key a read plan looks up by, so the case
// renderers -- which speak in schema elems -- can consume a plan.
func planElem(def *schema.Entity, p *query.Plan) (schema.Elem, error) {
	if p.By == nil {
		return nil, fmt.Errorf("ts: plan %s has no lookup", p.ID)
	}
	if p.By.Kind == query.LookupPrimary {
		return def.Key(), nil
	}
	if idx, ok := def.Index(schema.ProtoName(p.By.Index)); ok {
		return idx, nil
	}
	if prop, ok := def.Prop(schema.ProtoName(p.By.Index)); ok {
		if el, isElem := prop.(schema.Elem); isElem {
			return el, nil
		}
	}
	return nil, fmt.Errorf("ts: plan %s looks up by %q, which %s does not have",
		p.ID, p.By.Index, def.FullName())
}

// emitDehydrate writes the value → row conversion.
//
// Only components whose codec re-spells the value are converted; everything
// else is stored as it arrives. Today that is uuid-string -- IndexedDB cannot
// index a byte array -- and the backend names it rather than the type being
// tested here, which is what lets a second store choose differently.
//
// It walks Keys() rather than Props(), so an edge gets a conversion line only
// when it is part of a candidate key. Robot has three edges and one of them is
// in the slug index; only that one appears here.
func (t *Target) emitDehydrate(f *tsw.File, b StoreBackend, e *schema.Entity, name string) error {
	key := e.Key()
	keyUUID, err := storedAsUUIDText(b, key)
	if err != nil {
		return err
	}

	f.P("\t_dehydrate(v: ", name, "): [Key, any] {")
	f.P("\t\tconst w = v as unknown as any")

	if keyUUID {
		f.P("\t\tconst k = uuid.u8_str(v.", key.Names().Value, ")")
		f.P(`		if(k === undefined) throw this._err("invalid key", Code.InvalidArgument)`)
	} else {
		f.P("\t\tconst k = v.", key.Names().Value)
	}
	f.P("\t\tw.", key.Names().Value, " = k")

	if err := forEachUUIDComponent(b, e, false, func(write, read string) {
		f.P("\t\tw.", write, " = uuid.u8_str(v.", read, ")")
	}); err != nil {
		return err
	}

	f.P("\t\treturn [k, v]")
	f.P("\t}")
	f.P()
	return nil
}

// emitHydrate writes the row → value conversion, which includes the primary key
// where dehydrate handles it separately.
func (t *Target) emitHydrate(f *tsw.File, b StoreBackend, e *schema.Entity, name string) error {
	f.P("\t_hydrate(v: any): ", name, " {")

	if err := forEachUUIDComponent(b, e, true, func(write, read string) {
		f.P("\t\tv.", write, " = uuid.str_u8(v.", read, ")")
	}); err != nil {
		return err
	}

	f.P("\t\treturn create(this._schema, v)")
	f.P("\t}")
	f.P()
	return nil
}

// forEachUUIDComponent walks the candidate keys and calls fn for each component
// the backend stores as uuid text, with the path to write and the path to read.
//
// They differ for an edge: the write is `tenant.id` and the read is
// `tenant?.id`, because the edge may be absent. Note that the write is *not*
// guarded — `w.tenant.id = ...` throws when tenant is undefined, which is a
// live bug the consuming application works around by requiring every key edge
// in every caller's field mask. It is reproduced here; fixing it is a separate
// change with its own diff.
func forEachUUIDComponent(b StoreBackend, e *schema.Entity, includeKey bool, fn func(write, read string)) error {
	field := func(p *schema.Field) error {
		is, err := storedAsUUIDText(b, p)
		if err != nil {
			return err
		}
		if is {
			name := string(p.Names().Value)
			fn(name, name)
		}
		return nil
	}
	edge := func(p *schema.Edge) error {
		tk := targetKey(p)
		if tk == nil {
			return nil
		}
		is, err := storedAsUUIDText(b, p)
		if err != nil {
			return err
		}
		if is {
			name := string(p.Names().Value)
			fn(name+"."+string(tk.Names().Value), name+"?."+string(tk.Names().Value))
		}
		return nil
	}

	for _, key := range e.Keys() {
		if !includeKey && key == schema.Elem(e.Key()) {
			continue
		}

		switch k := key.(type) {
		case *schema.Field:
			if err := field(k); err != nil {
				return err
			}
		case *schema.Edge:
			if err := edge(k); err != nil {
				return err
			}
		case *schema.Index:
			for _, p := range k.Props() {
				switch m := p.(type) {
				case *schema.Field:
					if err := field(m); err != nil {
						return err
					}
				case *schema.Edge:
					if err := edge(m); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// storedAsUUIDText asks whether the backend stores p as canonical uuid text,
// which is the one codec whose conversion the generated table writes itself.
func storedAsUUIDText(b StoreBackend, p schema.Prop) (bool, error) {
	c, err := b.Codec(p)
	if err != nil {
		return false, err
	}
	return c == gen.CodecUUIDString, nil
}

func targetKey(e *schema.Edge) *schema.Field {
	if e.Target() == nil {
		return nil
	}
	return e.Target().Key()
}

// emitVersioned writes the optimistic-lock comparison, for an entity that has a
// version field.
//
// The comparison reads .seconds and .nanos, which is protoc-gen-es's Timestamp
// shape. ormcompat already guarantees a version field is a time, so the shape
// is known rather than assumed.
func (t *Target) emitVersioned(f *tsw.File, e *schema.Entity) {
	ver := e.Version()
	if ver == nil {
		return
	}
	a := "a." + string(ver.Names().Value)
	b := "b." + string(ver.Names().Value)

	f.P("\t_versioned(): boolean {")
	f.P("\t\treturn true")
	f.P("\t}")
	f.P()
	f.P("\t_compare(a: ValueOf<Desc> | EntityOf<Desc>, b: ValueOf<Desc> | EntityOf<Desc>): number {")
	f.P("\t\tif(", a, " === undefined) return 1")
	f.P("\t\tif(", b, " === undefined) return -1")
	f.P("\t\tconst d = ", a, ".seconds - ", b, ".seconds")
	f.P("\t\tif(d > 0) return 1")
	f.P("\t\tif(d < 0) return -1")
	f.P("\t\treturn ", a, ".nanos - ", b, ".nanos")
	f.P("\t}")
	f.P()
}

// emitGet writes the lookup, one case per read plan.
//
// The switch has no default beyond the error arm, and every case comes from a
// plan query.Derive built from Keys(), so a candidate key that cannot be
// looked up does not silently vanish. The predecessor's version of this ends
// in panic("unimplemented: key type not Field") and a unique edge reaches it.
//
// The control flow here -- the case labels, the guards, the error arms -- is
// the target's, read off the request messages. The store's share of each case
// is asked of the backend: how a row is found, and how a prop is spelled in a
// query.
func (t *Target) emitGet(f *tsw.File, b StoreBackend, e *entity, name string, set query.Set) error {
	reads := readPlans(set)
	if len(reads) == 0 {
		// The schema declares no get, so the contract has no GetRequest and a
		// method reading one would not compile. Generated or refused; never
		// half.
		return nil
	}

	def := e.def
	key := def.Key()

	f.P("\tget(req: MessageInitShape<typeof ", name, "GetRequestSchema>): Promise<", name, "> {")
	f.P("\t\tif(req.ref?.", e.keyProp, ` === undefined) return Promise.reject(this._err("key undefined", Code.InvalidArgument));`)
	// Destructured to the local name `key` so every case body below reads the
	// same whatever the oneof is called -- and in shorthand when they coincide,
	// which is every schema that spells it `key`.
	if e.keyProp == "key" {
		f.P("\t\tconst { key } = req.ref;")
	} else {
		f.P("\t\tconst { ", e.keyProp, ": key } = req.ref;")
	}
	f.P("\t\tswitch(key.case) {")

	for _, p := range reads {
		elem, err := planElem(def, p)
		if err != nil {
			return err
		}
		if elem == schema.Elem(key) {
			label, ok := caseLabel(e.ref, key)
			if !ok {
				label = string(key.Names().Value)
			}
			k, err := enc(b, key, "key.value")
			if err != nil {
				return err
			}
			get, err := b.GetExpr(def, "k")
			if err != nil {
				return err
			}
			f.P(`			case "`, label, `": {`)
			f.P("\t\t\t\tconst k = ", k, ";")
			f.P(`				if(k === undefined) return Promise.reject(this._err("invalid key", Code.InvalidArgument));`)
			f.P("\t\t\t\treturn ", get, ";")
			f.P("\t\t\t}")
			f.P()
			continue
		}
		if err := t.emitGetCase(f, b, e, elem); err != nil {
			return err
		}
	}

	f.P("\t\t\tdefault:")
	f.P("				return Promise.reject(this._err(`unknown key: ${key.case}`, Code.InvalidArgument));")
	f.P("\t\t}")
	f.P("\t}")
	return nil
}

func (t *Target) emitGetCase(f *tsw.File, b StoreBackend, e *entity, cand schema.Elem) error {
	label, ok := caseLabel(e.ref, cand)
	if !ok {
		label = defaultLabel(cand)
	}
	f.P(`			case "`, label, `": {`)

	if _, err := schema.VisitElem[struct{}](cand, &getCaseVisitor{f: f, b: b, e: e}); err != nil {
		return err
	}

	f.P("\t\t\t}")
	f.P()
	return nil
}

// getCaseVisitor writes the body of one lookup case.
//
// It is a visitor so that a new Elem variant is a compile error here. This is
// the exact spot the predecessor panics.
type getCaseVisitor struct {
	f *tsw.File
	b StoreBackend
	e *entity
}

func (v *getCaseVisitor) VisitField(field *schema.Field) (struct{}, error) {
	path, err := v.b.QueryPath(field)
	if err != nil {
		return struct{}{}, fmt.Errorf("ts: %s: %w", field.Name(), err)
	}
	k, err := enc(v.b, field, "key.value")
	if err != nil {
		return struct{}{}, err
	}
	where, err := v.b.WhereExpr(field.Entity(), "q")
	if err != nil {
		return struct{}{}, err
	}
	v.f.P("\t\t\t\tconst k = ", k)
	v.f.P("\t\t\t\tconst q = { ", queryKey(path, false), ": k }")
	v.f.P("\t\t\t\treturn ", where, ";")
	return struct{}{}, nil
}

func (v *getCaseVisitor) VisitEdge(edge *schema.Edge) (struct{}, error) {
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
	where, err := v.b.WhereExpr(edge.Entity(), "q")
	if err != nil {
		return struct{}{}, err
	}

	v.f.P("\t\t\t\tconst v = key.value;")
	v.f.P("\t\t\t\tif(v?.", tp, `?.case !== "`, tk.Names().Value, `"){`)
	v.f.P(`					return Promise.reject(this._err("composite query with non-keyed field not supported", Code.Unimplemented))`)
	v.f.P("\t\t\t\t}")
	v.f.P("\t\t\t\tconst q = { ", queryKey(path, true), ": ", val, " }")
	v.f.P("\t\t\t\treturn ", where, ";")
	return struct{}{}, nil
}

func (v *getCaseVisitor) VisitIndex(idx *schema.Index) (struct{}, error) {
	v.f.P("\t\t\t\tconst v = key.value;")

	// Guards first, in member order: an edge can only be addressed by its own
	// key, and anything else is refused at run time rather than mis-queried.
	for _, p := range idx.Props() {
		edge, isEdge := p.(*schema.Edge)
		if !isEdge {
			continue
		}
		tk := targetKey(edge)
		if tk == nil {
			return struct{}{}, fmt.Errorf("ts: %s points at an entity with no key", edge.Name())
		}
		v.f.P("\t\t\t\tif(v.", edge.Names().Value, "?.", v.e.targetKeyProp(edge), `?.case !== "`, tk.Names().Value, `"){`)
		v.f.P(`					return Promise.reject(this._err("composite query with non-keyed field not supported", Code.Unimplemented))`)
		v.f.P("\t\t\t\t}")
	}

	v.f.P("\t\t\t\tconst q = {")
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
	v.f.P("\t\t\t\t}")
	where, err := v.b.WhereExpr(idx.Entity(), "q")
	if err != nil {
		return struct{}{}, err
	}
	v.f.P("\t\t\t\treturn ", where, ";")
	return struct{}{}, nil
}

// queryKey spells a query-object property name the way the case shape always
// has: a lone field's is bare, an edge's or an index member's is quoted. The
// distinction is the predecessor's formatting, not the store's -- except that
// a path with a dot in it can never be bare, whatever the case shape says.
func queryKey(path string, quoted bool) string {
	if quoted || strings.ContainsRune(path, '.') {
		return "'" + path + "'"
	}
	return path
}

// enc wraps a value expression in the codec the backend chose for p.
//
// This is where CodecName stops being a validation-only fact: the backend
// names the transform, the runtime implements it, and the emitted call is the
// name's meaning. An edge's codec is its target key's, which the backend
// already resolves.
func enc(b StoreBackend, p schema.Prop, expr string) (string, error) {
	c, err := b.Codec(p)
	if err != nil {
		return "", err
	}
	switch c {
	case gen.CodecUUIDString:
		return "uuid.u8_str(" + expr + ")", nil
	case gen.CodecIdentity, gen.CodecJSON:
		// A json-coded value is stored as the document it already is; there is
		// nothing to re-spell on the way into a lookup.
		return expr, nil
	default:
		return "", fmt.Errorf("ts: no encoder for codec %q (this is a calque bug)", c)
	}
}

// defaultLabel is the fallback when the Ref message is not in the request.
//
// It is the predecessor's computation, kept only so a schema compiled without
// its service still emits something readable. When the Ref is present — which
// in production it always is — the descriptor answers instead.
func defaultLabel(cand schema.Elem) string {
	if p, ok := cand.(schema.Prop); ok {
		return string(p.Names().Value)
	}
	return toCamel(string(cand.Name()))
}

// toCamel lower-camels an underscore-separated name, matching what
// ettle/strcase.ToCamel does for the names an index can have.
func toCamel(s string) string {
	var out []rune
	upper := false
	for i, r := range s {
		switch {
		case r == '_' || r == '-':
			upper = true
		case upper:
			out = append(out, upperRune(r))
			upper = false
		case i == 0:
			out = append(out, lowerRune(r))
		default:
			out = append(out, r)
		}
	}
	return string(out)
}

// upperRune and lowerRune are ASCII, and target/service has its own copy of the
// first one.
//
// Six duplicated lines, kept: the two callers are toCamel here and pascal
// there, and both carry a comment saying they reproduce a specific generator's
// spelling and must not be replaced by a casing library. A shared helper is the
// first half of that library, and the reason it would be wrong is written down
// twice already.
func upperRune(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return r - ('a' - 'A')
	}
	return r
}

func lowerRune(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}
