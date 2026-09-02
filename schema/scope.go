package schema

import (
	"fmt"
	"strings"
)

// ScopeSpec is the entity's narrowing declaration: how a row is reached from
// whatever a read is narrowed by.
//
// Exactly one of the three has to be said. Declared separates "said none"
// from "said nothing", which the annotation cannot do on its own -- an absent
// message and a message full of zeroes decode the same way, and the whole
// point of the check below is that those two must not.
type ScopeSpec struct {
	// Via is the edges from this entity to the basis, in order.
	Via []Ref
	// None means this entity narrows by nothing.
	None bool
	// Basis means this entity is what the others narrow against.
	Basis bool
	// Elsewhere means the application narrows it, by something this
	// vocabulary cannot express.
	Elsewhere bool
	// Declared is whether the schema carried a scope at all.
	Declared bool
}

// IsScopedElsewhere reports whether this entity is narrowed by the application
// rather than here.
//
// It generates what `none` generates, which is nothing. It is asked separately
// because the two are different claims -- one says these rows are everybody's,
// the other says they are somebody's and the wall is somewhere else -- and a
// target that wants to say so in its output needs to be able to tell them
// apart.
func (e *Entity) IsScopedElsewhere() bool { return e.spec.Scope.Elsewhere }

// ScopePath is the edges from this entity to the basis, in declaration order.
// Resolved by Build; empty for the basis itself and for an unscoped entity.
func (e *Entity) ScopePath() []*Edge { return e.scopePath }

// IsScopeBasis reports whether this entity is the one the others narrow
// against.
func (e *Entity) IsScopeBasis() bool { return e.spec.Scope.Basis }

// ScopeBasis is the entity a read of this one narrows against: itself when it
// is the basis, the far end of ScopePath otherwise, and nil when it narrows by
// nothing.
func (e *Entity) ScopeBasis() *Entity {
	switch {
	case e.spec.Scope.Basis:
		return e
	case len(e.scopePath) > 0:
		return e.scopePath[len(e.scopePath)-1].Target()
	default:
		return nil
	}
}

// IsScoped reports whether reads of this entity are narrowed at all.
func (e *Entity) IsScoped() bool { return e.ScopeBasis() != nil }

// requireScope holds the rule that makes a wall a wall: in a schema where
// anything declares a scope, everything must.
//
// It is deliberately not "every entity, always". A schema that never mentions
// narrowing is a schema that does not want it, and forcing the word on it
// would make the vocabulary about one application's problem. But the moment
// one entity says it answers to something, silence stops being a default and
// starts being an omission -- and the two mistakes are not the same size. An
// entity walled that should not be shows an empty screen, which somebody
// reports within the hour. An entity left unwalled by accident serves one
// customer's rows to another, and nothing anywhere fails.
//
// So the dangerous answer is the one that has to be typed. `none` is one word.
func requireScope(entities []*Entity, diags *Diagnostics) {
	var scoped bool
	for _, e := range entities {
		if e.spec.Scope.Declared {
			scoped = true
			break
		}
	}
	if !scoped {
		return
	}

	var basis []*Entity
	for _, e := range entities {
		if e.spec.Scope.Basis {
			basis = append(basis, e)
		}
		if e.spec.Scope.Declared {
			continue
		}
		diags.At(e.FullName()).For(e.Source()).Hintf("{scope}",
			"this schema narrows its reads, and this entity does not say how it is reached",
			"say `scope: {via: [...]}` to name the edges that reach the basis, `scope: {basis: true}` if this is the basis, `scope: {none: true}` if it answers to nobody, or `scope: {elsewhere: true}` if the application narrows it by something this vocabulary cannot say")
	}

	switch len(basis) {
	case 0:
		diags.Addf("", "this schema narrows its reads, but no entity says `scope: {basis: true}`; something has to be the thing the others are narrowed against")
	case 1:
	default:
		names := make([]string, 0, len(basis))
		for _, e := range basis {
			names = append(names, e.FullName())
		}
		diags.Addf("", "there can be only one scope basis, but %s are all marked", strings.Join(names, ", "))
	}
}

// resolveScope resolves the declared path against the entity's edges and the
// entities they reach.
//
// Only an edge can be a hop, for the same reason only an edge can be a list
// filter: narrowing by a scalar needs words -- equality, a set, an interval --
// this vocabulary does not have yet, and guessing at equality is worse than
// saying so.
func resolveScope(e *Entity, diags *Diagnostics) {
	// The message: scope is declared in (orm.message), so every problem with it
	// was written there even when it names a prop somewhere else.
	at := diags.At(e.FullName()).For(e.Source())
	sc := e.spec.Scope

	if !sc.Declared {
		return
	}

	// The three arms are alternatives, not a set. Saying two of them does not
	// compose into anything, so it is refused rather than resolved by
	// precedence -- a precedence rule is a thing to remember, and the whole
	// annotation exists so that nothing has to be remembered.
	said := make([]string, 0, 3)
	if len(sc.Via) > 0 {
		said = append(said, "via")
	}
	if sc.None {
		said = append(said, "none")
	}
	if sc.Basis {
		said = append(said, "basis")
	}
	if sc.Elsewhere {
		said = append(said, "elsewhere")
	}
	switch len(said) {
	case 1:
	case 0:
		at.Hintf("{scope}",
			"the scope is empty, and an empty scope does not say anything",
			"say `via`, `basis`, `none`, or `elsewhere`; omitting the annotation entirely is what a forgotten entity looks like, so it cannot mean the same as one of them")
		return
	default:
		at.Addf("{scope}", "%s are alternatives, but this says %s",
			strings.Join(said[:len(said)-1], ", "), strings.Join(said, " and "))
		return
	}

	if len(sc.Via) == 0 {
		return
	}

	e.scopePath = nil
	from := e
	for n, ref := range sc.Via {
		where := fmt.Sprintf("{scope}.via[%d]", n)

		p, ok := from.Prop(ref.Name)
		if !ok {
			if from == e {
				at.Addf(where, "no prop named %s", ref.Name)
			} else {
				at.Addf(where, "%s has no prop named %s", from.FullName(), ref.Name)
			}
			return
		}
		if p.Number() != ref.Number {
			at.Hintf(where,
				fmt.Sprintf("%s is field %d, not %d", ref.Name, p.Number(), ref.Number),
				"a ref names a prop by name and number, so that renaming or renumbering one is loud rather than silent")
			return
		}
		edge, isEdge := p.(*Edge)
		if !isEdge {
			at.Hintf(where,
				fmt.Sprintf("%s is a field, and a hop follows an edge", ref.Name),
				"narrowing by a scalar needs words this vocabulary does not have yet -- equality, a set, an interval")
			return
		}

		// A to-many hop would make the row's scope a set rather than a value,
		// and "in scope if any of them is" is a different question from the
		// one every other hop answers. Refused until something needs it and
		// can say which it means.
		if edge.IsList() {
			at.Hintf(where,
				fmt.Sprintf("%s is a to-many edge, and a hop has to name one row", ref.Name),
				"a row reached through many is in scope if any of them is, or if all of them are; those are different rules and neither is safe to assume")
			return
		}

		e.scopePath = append(e.scopePath, edge)
		from = edge.Target()
		if from == nil {
			return
		}
	}

	// The path has to arrive somewhere that the set actually applies to.
	// Landing on an entity that is not the basis means the declaration is one
	// hop short, and a short path narrows by the wrong thing rather than by
	// nothing -- the failure it would produce is a wall in the wrong place,
	// which looks like it is working.
	if !from.spec.Scope.Basis {
		at.Hintf("{scope}.via",
			fmt.Sprintf("this path ends at %s, which is not the basis", from.FullName()),
			"a path narrows against the entity marked `basis: true`; add the remaining hops that reach it")
	}
}
