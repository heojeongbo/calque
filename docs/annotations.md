# Annotations

What you write in a `.proto` to describe a schema, what calque infers when you
write nothing, and what it refuses.

This is the vocabulary. For the shape — file layout, the message names calque
looks up, the patch companions — see [Proto conventions](conventions.md).

The vocabulary is [`buf.build/orm/orm`](https://buf.build/orm/orm)'s. calque
carries its own copy under `proto/calque/orm/`, in package `calque.orm`, with
the same extension numbers — and extensions resolve by number, so your files
still say `import "orm.proto"` and `(orm.field)`. A schema written against a
*newer* upstream is not silently accepted: an option carrying a field this
calque does not know is an error saying so.

```proto
extend google.protobuf.MessageOptions { MessageOptions message = 45001; }
extend google.protobuf.FieldOptions   { FieldOptions   field   = 45101;
                                        EdgeOptions    edge    = 45102; }
```

## An entity

A message is an entity when it carries `option (orm.message)`. A message that
does not is not an entity, and that is not an error — it is how a nested value
type is spelled.

```proto
message User {
  bytes id = 1 [(orm.field) = {type: TYPE_UUID key: true default: ""}];
  option (orm.message) = {rpc: {crud: true}};
}
```

Every entity needs exactly one key. A message with `(orm.message)` and no
`key: true` is refused.

## `(orm.field)`

| field | type | means |
|---|---|---|
| `disabled` | bool | not stored at all — a computed value that happens to be on the message |
| `type` | `Type` | the stored type. Unset means deduced from the proto kind |
| `key` | bool | the primary key. Exactly one per entity |
| `unique` | bool | unique, and therefore a way to look a row up |
| `nullable` | bool | may be null |
| `immutable` | bool | cannot change after insert, so it is not in a patch |
| `default` | string | has a default |
| `version` | `VersionOptions` | the optimistic-lock field. Written `version: {}` |
| `erased` | `ErasedOptions` | the soft-delete stamp. Written `erased: {}` |

Marking a field `key: true` also makes it unique, immutable and not nullable.
Saying the opposite of any of those in the same annotation is an error rather
than something quietly overridden.

### `version:` and `erased:` are messages, not booleans

They are empty messages, and presence is what turns them on:

```proto
google.protobuf.Timestamp date_updated = 14 [(orm.field) = {version: {}}];
```

`version: true` does not compile. This is inherited from the upstream
vocabulary, and it is the single most common thing to get wrong.

Both must be `time`. A version field cannot be the key, unique, nullable or
immutable. An erased field cannot be the key, unique or immutable, cannot also
be the version, and *is* nullable — being null is how it says the row is still
there. Writing `nullable: false` next to `erased: {}` is refused rather than
ignored.

There is at most one of each per entity.

### `default` is about presence, not value

```proto
string alias = 4 [(orm.field) = {default: ""}];
```

That field has a default. `default: ""` and no `default` at all are different
things, because the option's presence is the signal and the string is only the
value. It is why the annotation appears with an empty string all over real
schemas — it is saying "this has a default", not "the default is empty".

What a default lowers to depends on the backend. On ent it becomes
`.Optional()`, not `.Default(...)`; see [the Go target](targets/go.md).

## `(orm.edge)`

An edge is a reference to another entity, stored as that entity's key.

```proto
Tenant tenant = 2 [(orm.edge) = {}];
```

| field | type | means |
|---|---|---|
| `disabled` | bool | not stored |
| `bind` | `Ref` | reserved; accepted so a schema carrying one is not refused, and read by nothing |
| `from` | `Ref` | this edge is the back reference of a named edge on the target |
| `unique` | bool | unique, and therefore a way to look a row up |
| `nullable` | bool | may be null |
| `immutable` | bool | cannot change after insert |
| `default` | string | has a default |

There is no `type`, no `key`, no `version` and no `erased` on an edge. Its
stored type is always the target's key type.

An edge must point at a message, that message must be an entity, and a map
cannot be an edge. A repeated edge cannot be unique.

### `from:` — back references

```proto
message Tenant {
  repeated User users = 3 [(orm.edge) = {from: {name: "tenant" number: 2}}];
}
```

The named edge must exist on the target, must be an edge rather than a field,
and must agree on both name and number. If neither side is repeated the relation
is one-to-one, and both sides become unique.

## `Ref` — naming by name *and* number

```proto
{name: "alias" number: 4}
```

Both have to match. That is the point: renaming a field, or renumbering it,
breaks the reference loudly instead of pointing at whatever now occupies the
number.

## `(orm.message)`

```proto
option (orm.message) = {
  rpc: {crud: true}
  indexes: [{name: "slug" refs: [...] unique: true}]
};
```

| field | type | means |
|---|---|---|
| `disabled` | bool | not an entity after all |
| `rpc` | `RpcOptions` | which operations exist |
| `indexes` | repeated `Index` | indexes over more than one prop |
| `scope` | `Scope` | what this entity answers to — see [below](#scope) |

### `rpc`

| field | means |
|---|---|
| `disabled` | no operations |
| `crud` | all four: add, get, patch, erase |
| `add` / `get` / `patch` / `erase` | one each, itself carrying `disabled` |
| `list` | the fifth, declared and never implied — see below |

An operation is on when it is not disabled and either `crud` is set or that
operation was named. So `crud: true` plus `patch: {disabled: true}` is three
operations, and `get: {}` alone is one.

`list` is calque's addition to the vocabulary — upstream stops at erase — and
`crud` does not enable it: which entities are listable is an API decision a
schema states one entity at a time. Its `filters` name the edges a listing may
narrow by, each a [`Ref`](#ref--naming-by-name-and-number) so a rename is
loud; a field there is refused, because narrowing by a scalar needs words —
equality, a set, an interval — this vocabulary does not have yet:

```proto
rpc: {
  crud: true
  list: {filters: [{name: "tenant", number: 2}]}
}
```

A schema that says `list` imports calque's published superset of the
vocabulary ([`proto/orm`](../proto/orm)) instead of upstream's; the two agree
on every number upstream has, and a drift test holds it that way.

### `indexes`

| field | type | means |
|---|---|---|
| `disabled` | bool | skipped |
| `name` | string | required |
| `refs` | repeated `Ref` | the members, in index order |
| `unique` | bool | unique, and therefore a way to look a row up |
| `immutable` | bool | |
| `hidden` | bool | unique, but not offered as a lookup |
| `includes_erased` | bool | a unique index that covers erased rows too |

An index must be named and must have at least one ref. `includes_erased` on a
non-unique index is an error, because it says nothing about one.

Two things worth knowing before you rely on an index:

- **A non-unique index is not emitted by the Dexie backend at all.** Its schema
  string is built from the entity's lookups, and a non-unique index is not one.
  See [the TypeScript target](targets/typescript.md).
- **`hidden: true` means the store gets the index and the API does not.** It is
  a constraint you want enforced without offering a lookup by it.

### `scope`

`scope` is calque's second addition, and it answers one question per entity:
**how is a row reached from whatever a read is narrowed by?** Exactly one of
three words:

| | means |
|---|---|
| `basis: true` | this entity *is* what the others are narrowed against |
| `via: [<Ref>, …]` | follow these edges, in order, to reach the basis |
| `none: true` | narrows by nothing; every row is in scope for everybody |
| `elsewhere: true` | narrowed, but by something this vocabulary cannot say, so the application does it |

```proto
// The basis.
option (orm.message) = {rpc: {crud: true}, scope: {basis: true}};

// One hop: this row's tenant.
option (orm.message) = {
  rpc: {crud: true}
  scope: {via: [{name: "tenant", number: 2}]}
};

// Two hops: this row's robot's tenant.
option (orm.message) = {
  rpc: {crud: true}
  scope: {via: [{name: "robot", number: 3}, {name: "tenant", number: 2}]}
};
```

What it declares is the **path**, which is a property of the schema. It does
not declare the **set** — which rows this caller may see — because that is a
property of the caller and cannot be known at generation. The target emits a
seam for it; see [the Go target](targets/go.md).

Three things follow from how it is checked:

- **A schema that never says `scope` is unchanged.** Narrowing is opt-in, and
  a vocabulary should not make one application's problem everybody's.
- **A schema where anything says `scope` must say it everywhere.** Once one
  entity answers to something, silence stops being a default and starts being
  an omission. The two mistakes are not the same size: an entity walled that
  should not be shows an empty screen somebody reports within the hour, while
  an entity left unwalled by accident serves one customer's rows to another
  and nothing anywhere fails. So `none` has to be typed out — it is one word,
  and it is the dangerous one.
- **A path must arrive at the basis.** Ending one hop short narrows by the
  wrong thing rather than by nothing, which is worse: it looks like it works.

Hops are edges, and each is a [`Ref`](#ref--naming-by-name-and-number) so a
rename is loud. A field is refused here for the same reason it is in
`list.filters` — narrowing by a scalar needs words this vocabulary does not
have yet. A to-many edge is refused too: "in scope if any of them is" and "if
all of them are" are different rules, and neither is safe to assume.

`elsewhere` is the word for what those refusals leave over. It generates
exactly what `none` generates, which is nothing, and it is a separate word
anyway — because `none` says *these rows are everybody's* and `elsewhere` says
*these rows are somebody's and the wall is somewhere else*. Auditing a schema
means telling "public by design" from "go and check", and a comment cannot be
grepped for with the confidence a declaration can. The Go target writes the
distinction into its output too, so a reader of the generated server does not
have to go back to the schema to learn the absence was deliberate.

## When you annotate nothing

A field with no annotation is still a field, with its type deduced. The rules,
in the order they are applied:

| the proto says | the schema gets |
|---|---|
| any non-message kind | the matching type — `string`, `bool`, `int32`, `bytes`, … |
| `map<K, V>` | `json` — a map is a document, not a relation |
| `google.protobuf.Timestamp` | `time` |
| `google.protobuf.Struct` or `Value` | `json` |
| any other message | `json` |

So `Profile profile = 9;` with no `(orm.edge)` is stored as a document, and
`map<string, string> labels = 7;` needs no annotation at all.

**`TYPE_UUID` is never deduced.** A `bytes` field is bytes until you say
otherwise, because deducing from length would make the field's meaning depend on
the data in it:

```proto
bytes id = 1 [(orm.field) = {type: TYPE_UUID key: true default: ""}];
```

### Nullability

For a **field**:

1. repeated is never nullable — proto cannot tell an empty list from an absent one
2. `nullable: true`, or the `optional` keyword, means nullable
3. otherwise, presence means nullable — **except for `time`**
4. otherwise not

The exception in (3) exists because every message field has presence, and
`google.protobuf.Timestamp` is a message. Without it every timestamp in every
schema would be nullable and no annotation could say otherwise.

For an **edge**, presence is *not* read as nullability — only `nullable: true`
or `optional` is. The rules differ on purpose: a message field's presence says
something about the value, an edge's says something about the reference.

## Types

Values under 64 are the proto kinds and carry their numbers. The three above are
storage concepts proto has no kind for.

`TYPE_DOUBLE` `TYPE_FLOAT` `TYPE_INT64` `TYPE_UINT64` `TYPE_INT32`
`TYPE_FIXED64` `TYPE_FIXED32` `TYPE_BOOL` `TYPE_STRING` `TYPE_MESSAGE`
`TYPE_BYTES` `TYPE_UINT32` `TYPE_ENUM` `TYPE_SFIXED32` `TYPE_SFIXED64`
`TYPE_SINT32` `TYPE_SINT64` — and `TYPE_INT` (an alias of `TYPE_INT64`),
`TYPE_UINT` (an alias of `TYPE_UINT64`).

**`TYPE_UUID` = 64**, **`TYPE_TIME` = 65**, **`TYPE_JSON` = 66**.

A field cannot be a message type. If you wrote `type: TYPE_MESSAGE`, you wanted
either `TYPE_JSON` or an `(orm.edge)`, and the error says so.

## Errors

Every error names a place and a path, and says what is wrong with the schema,
not with calque. They are collected rather than reported one at a time, so a
file with four problems tells you about four problems.

```
apptest.proto:47:3: apptest.User.alias: no prop named nope
apptest.proto:38:1: apptest.User.{indexes}(slug).refs[1]: alias is field 4, not 7
	a ref names a prop by name and number, so that renaming or renumbering one is loud rather than silent
```

The `file:line:column` is what protoc and buf print, so an editor already knows
how to jump to it. The path after it names the thing rather than the text —
which is a different question, and the one you need to read the message.

The two point at different granularities on purpose. A rule broken by an
annotation on one field names that field's line; a rule broken by something
written in `option (orm.message)` names the message, because that is where it
was written even when it mentions a prop declared elsewhere.

A position is absent only when the request carried no spans for that file, which
happens for a file that is imported and not generated. Then the line is dropped
and the path is all there is.

Validation happens in two passes: everything about annotations first, and only
if that passes, everything about structure. So an error about a broken reference
is never noise from an annotation that was going to be rejected anyway.

| what you wrote | what it says |
|---|---|
| both `(orm.field)` and `(orm.edge)` | `only one of "orm.field" or "orm.edge" can be specified` |
| `type: TYPE_MESSAGE` | `a field cannot be a message type` |
| no `key: true` anywhere | `no key is defined` |
| two `key: true` | `there can be only one key, but id(1) and alias(2) are both marked` |
| `key: true unique: false` | `the key must be unique` |
| `key: true nullable: true` | `the key cannot be nullable` |
| `key: true immutable: false` | `the key must be immutable` |
| `(orm.edge)` on a scalar | `an edge must reference a message, but this is string` |
| `(orm.edge)` on a map | `a map cannot be an edge` |
| edge to a non-entity | `invalid.Plain is not an entity` |
| repeated edge with `unique: true` | `an edge with repeated cardinality cannot be unique` |
| index with no `refs` | `an index must reference at least one prop` |
| index with no `name` | `an index must be named` |
| `refs` naming nothing | `no prop named nope` |
| `refs` with the wrong number | `alias is field 4, not 7` |
| `includes_erased` without `unique` | `includes_erased says nothing about an index that is not unique` |
| `key: true version: {}` | `the version field cannot be the key` |
| `unique: true version: {}` | `the version field cannot be unique, nullable or immutable` |
| `version: {}` on a string | `only the time type supports versioning, but this is string` |
| two `version: {}` | `there can be only one version field; a is already one` |
| `key: true erased: {}` | `the erased field cannot be the key` |
| `unique: true erased: {}` | `the erased field cannot be unique or immutable` |
| `version: {} erased: {}` | `the erased field cannot also be the version field` |
| `erased: {}` on a string | `only the time type can say that a row was erased, but this is string` |
| `nullable: false erased: {}` | `the erased field is nullable, since being null is how it says the row is still there` |
| two `erased: {}` | `there can be only one erased field; a is already one` |
| `filters:` naming a field | `alias is a field, and a filter narrows by an edge` |
| `filters:` with the wrong number | `owner is field 2, not 7` |
| `filters:` naming one prop twice | `owner is already filters[0]; a duplicate arm would make the generated oneof invalid` |
| `from:` naming nothing | `back reference names nope, which invalid.T does not have` |
| `from:` with the wrong number | `back reference names wrong as field 10, but it is field N` |
| `from:` naming a field | `back reference names alias, which is a field rather than an edge` |
| repeated edge whose `from:` is unique | `back reference parent is unique, so this edge cannot be repeated` |
| an option field this calque does not know † | `(orm.field) carries a field this calque does not know` |

Every row above is a fixture under `testdata/proto/invalid/`, named after the
mistake, and a test asserts that the corpus, the table the Go tests pin the
messages with, and this list are one set — so this list cannot drift from what
the code actually refuses.

† is the exception, and the only one. An unknown option field cannot be written
in `.proto` source: to carry one, the bytes have to name an extension the
compiler would reject. It is tested against a synthesized message instead, so it
has a rule and a message but no fixture to be named after, and the test that
holds the other rows in step is told about this one by hand.

## A complete example

This is `testdata/proto/valid/apptest.proto`, which every downstream test runs
against.

```proto
edition = "2023";
package apptest;

import "google/protobuf/timestamp.proto";
import "orm.proto";

option features.field_presence = IMPLICIT;
option go_package = "example.com/apptest/oas";

message Tenant {
  bytes id = 1 [(orm.field) = {type: TYPE_UUID key: true default: ""}];
  string alias = 4 [(orm.field) = {unique: true default: ""}];
  string name = 5 [(orm.field) = {default: ""}];
  google.protobuf.Timestamp date_created = 15 [(orm.field) = {immutable: true default: ""}];

  option (orm.message) = {rpc: {crud: true}};
}

message User {
  bytes id = 1 [(orm.field) = {type: TYPE_UUID key: true default: ""}];

  Tenant tenant = 2 [(orm.edge) = {}];

  string alias = 4 [(orm.field) = {default: ""}];
  string name = 5 [(orm.field) = {default: ""}];

  // No annotation at all: a map deduces to json.
  map<string, string> labels = 7;

  // Explicit presence, so this one really is nullable.
  string lock = 8 [features.field_presence = EXPLICIT, (orm.field) = {nullable: true}];

  // A message with no (orm.edge) is stored, not related: json.
  Profile profile = 9;

  google.protobuf.Timestamp date_updated = 14 [(orm.field) = {version: {}}];
  google.protobuf.Timestamp date_created = 15 [(orm.field) = {immutable: true default: ""}];

  // Opted out entirely: computed, never stored.
  string state = 16 [(orm.field) = {disabled: true}];

  option (orm.message) = {
    rpc: {crud: true}
    indexes: [{
      name: "slug"
      refs: [{name: "alias" number: 4}, {name: "tenant" number: 2}]
      unique: true
    }]
  };
}

// Not an entity: no (orm.message).
message Profile {
  string bio = 1;
}
```
