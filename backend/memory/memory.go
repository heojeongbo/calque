// Package memory is the in-memory backend: the reference store.
//
// Its first consumer is the conformance suite, and that is not a demotion. The
// suite docs/conformance.md promises is "written once against the contract and
// run against every backend", which needs one backend whose semantics are the
// contract's -- a store that holds every constraint it claims, runs in plain
// Node with nothing installed, and is read by tests rather than by products.
// Generated tables over it are how the TypeScript target's output gets
// exercised at all; the predecessor's never was.
//
// It also exists to be honest about the capability machinery. Both shipped
// stores answer yes to almost everything, so the shortfall kinds the config
// can accept were unreachable outside unit fakes; this backend's `deny` makes
// them reachable with a registered backend, which is what the refusal text and
// the acceptance flow are tested through.
package memory

import (
	"fmt"
	"slices"
	"strings"

	"github.com/heojeongbo/calque/gen"
	"github.com/heojeongbo/calque/schema"
)

// Options is the `memory:` config section.
type Options struct {
	// Deny names capabilities to answer false, so a schema can be refused by a
	// real backend instead of a test fake. The store itself holds everything
	// it holds whatever this says; deny changes the claim, not the code.
	Deny []string `yaml:"deny"`

	// MaxIndexArity caps the widest compound index, 0 meaning no limit --
	// again for exercising the refusal, since a Map has no such opinion.
	MaxIndexArity int `yaml:"max_index_arity"`

	// Accept is the capability shortfalls to warn about rather than refuse,
	// named one at a time, exactly as dexie's accept is.
	Accept []string `yaml:"accept"`
}

// deniable is every capability deny may name. partial_index and binary_key
// are already answered false and denying one is a no-op, permitted so a
// config that lists what it relies on does not have to know the defaults.
var deniable = []string{
	"unique_compound_index",
	"partial_index",
	"binary_key",
	"transactions",
}

// Backend is the in-memory backend.
type Backend struct {
	opts Options
}

// New returns the backend.
func New() *Backend { return &Backend{} }

func (b *Backend) Name() string { return "memory" }

func (b *Backend) Configure(cfg *gen.Config, section string) error {
	var opts Options
	if _, err := cfg.Section(section, &opts); err != nil {
		return err
	}

	for _, name := range opts.Deny {
		if !slices.Contains(deniable, name) {
			return fmt.Errorf("memory: deny %q is not a capability\n\tcalque knows: %s",
				name, strings.Join(deniable, ", "))
		}
	}

	// A misspelled kind would accept nothing and look like it accepted
	// something -- the same failure dexie's accept guards against.
	known := map[string]bool{}
	for _, k := range gen.AllShortfallKinds() {
		known[string(k)] = true
	}
	for _, name := range opts.Accept {
		if !known[name] {
			return fmt.Errorf("memory: accept %q is not a shortfall kind\n\tcalque knows: %s",
				name, strings.Join(gen.ShortfallKindNames(), ", "))
		}
	}

	b.opts = opts
	return nil
}

// Strict is true: the reference store is meant to hold what the schema says,
// and a shortfall against it is a schema to fix or an accept to write down.
func (b *Backend) Strict() bool { return true }

// Accepts refines Strict per kind, from the config's accept list.
func (b *Backend) Accepts(kind gen.ShortfallKind) bool {
	return slices.Contains(b.opts.Accept, string(kind))
}

// Capabilities states what the reference store holds -- minus whatever the
// config denied, which is a claim about the run rather than about the code.
func (b *Backend) Capabilities() gen.Capabilities {
	deny := func(name string) bool { return slices.Contains(b.opts.Deny, name) }
	return gen.Capabilities{
		// A scan-checked constraint is still a constraint: two rows with the
		// same tuple are refused with AlreadyExists, which the runtime
		// package's tests measure.
		UniqueCompoundIndex: !deny("unique_compound_index"),
		// The store does not narrow a unique index to the rows a predicate
		// matches, so an entity that erases softly keeps its name forever --
		// the same honest no as IndexedDB's.
		PartialIndex: false,
		// The runtime's Key is string | number; a byte string cannot be one
		// without widening a type every backend's generated code names.
		BinaryKey:     false,
		Transactions:  !deny("transactions"),
		MaxIndexArity: b.opts.MaxIndexArity,
		Codecs: []gen.CodecName{
			gen.CodecIdentity,
			gen.CodecUUIDString,
			gen.CodecJSON,
		},
	}
}

// Codec is how a value is written: the same answers dexie gives, deliberately,
// so that every registered store holds the same representation and a row can
// move between them -- conformance item 7 as a design choice rather than a
// coincidence.
func (b *Backend) Codec(p schema.Prop) (gen.CodecName, error) {
	switch p.Type() {
	case schema.TypeUUID:
		return gen.CodecUUIDString, nil
	case schema.TypeJSON:
		return gen.CodecJSON, nil
	case schema.TypeMessage:
		if e, ok := p.(*schema.Edge); ok && e.Target() != nil && e.Target().Key() != nil {
			return b.Codec(e.Target().Key())
		}
		return gen.CodecJSON, nil
	default:
		return gen.CodecIdentity, nil
	}
}

// DefaultRuntime is the npm package whose TableBase the generated code
// extends when `ts.runtime` is not set.
func (b *Backend) DefaultRuntime() string { return "@heojeongbo/calque-memory" }

// SchemaExpr declares one table to the runtime: its key path and its indexes,
// as a literal, because this store's schema has structure rather than a
// mini-DSL.
//
// It covers Keys() and then the hidden unique indexes Keys() leaves out.
// Hidden means "not a lookup", not "not a constraint": the store still has to
// hold the uniqueness, and a reference store that quietly dropped it would be
// reproducing the exact silence conformance item 3 is about. The dexie schema
// string has the same gap and records it in its own tests; here it is closed,
// because this store answers for the contract rather than for a predecessor.
func (b *Backend) SchemaExpr(e *schema.Entity) (string, error) {
	if e.Key() == nil {
		return "", fmt.Errorf("memory: %s has no key", e.FullName())
	}

	var sb strings.Builder
	sb.WriteString(`{ key: "` + string(e.Key().Names().Value) + `", indexes: [`)

	first := true
	write := func(key schema.Elem) error {
		paths, err := indexPaths(key)
		if err != nil {
			return fmt.Errorf("memory: %s: %w", e.FullName(), err)
		}
		if !first {
			sb.WriteString(", ")
		}
		first = false
		sb.WriteString(`{ paths: ["` + strings.Join(paths, `", "`) + `"], unique: true }`)
		return nil
	}

	for _, key := range e.Keys() {
		if key == schema.Elem(e.Key()) {
			continue
		}
		if err := write(key); err != nil {
			return "", err
		}
	}
	for _, idx := range e.Indexes() {
		if !idx.IsUnique() || !idx.IsHidden() {
			continue
		}
		if err := write(idx); err != nil {
			return "", err
		}
	}
	sb.WriteString("] }")
	return sb.String(), nil
}

// indexPaths is where each member of a candidate key lives in a row.
func indexPaths(key schema.Elem) ([]string, error) {
	return schema.VisitElem[[]string](key, pathsVisitor{})
}

type pathsVisitor struct{}

func (pathsVisitor) VisitField(f *schema.Field) ([]string, error) {
	return []string{string(f.Names().Value)}, nil
}

func (pathsVisitor) VisitEdge(e *schema.Edge) ([]string, error) {
	path, err := edgePath(e)
	if err != nil {
		return nil, err
	}
	return []string{path}, nil
}

func (v pathsVisitor) VisitIndex(idx *schema.Index) ([]string, error) {
	var out []string
	for _, p := range idx.Props() {
		one, err := schema.VisitProp[[]string](p, v)
		if err != nil {
			return nil, fmt.Errorf("{indexes}(%s): %w", idx.Name(), err)
		}
		out = append(out, one...)
	}
	return out, nil
}

// edgePath is an edge's place in a row: its target's key under its own name,
// exactly the nested shape the message already has. There is no compat switch
// here and never will be; this store has no predecessor to reproduce.
func edgePath(e *schema.Edge) (string, error) {
	if e.Target() == nil || e.Target().Key() == nil {
		return "", fmt.Errorf("%s points at an entity with no key", e.Name())
	}
	return string(e.Names().Value) + "." + string(e.Target().Key().Names().Value), nil
}

// GetExpr reads one row by primary key.
func (b *Backend) GetExpr(_ *schema.Entity, key string) (string, error) {
	return "this._get(" + key + ")", nil
}

// WhereExpr reads one row by a secondary candidate key.
func (b *Backend) WhereExpr(_ *schema.Entity, query string) (string, error) {
	return "this._find(" + query + ")", nil
}

// QueryPath is how a query object spells a prop: the value spelling, nested
// for an edge, which is also exactly how the row carries it.
func (b *Backend) QueryPath(p schema.Prop) (string, error) {
	return schema.VisitProp[string](p, queryPathVisitor{})
}

type queryPathVisitor struct{}

func (queryPathVisitor) VisitField(f *schema.Field) (string, error) {
	return string(f.Names().Value), nil
}

func (queryPathVisitor) VisitEdge(e *schema.Edge) (string, error) {
	return edgePath(e)
}
