# The TypeScript target

Emits tables over [Dexie](https://dexie.org) and IndexedDB, typed against
[protobuf-es](https://github.com/bufbuild/protobuf-es) messages.

```yaml
targets:
  - {target: ts, backend: dexie, out: ts}
```

**Status: complete.** Against the real proto tree it replaces, it produces 28
of 28 files byte-identical to what `protoc-gen-orm-ts` produces.

## What it emits

One directory per proto package, with the package's dots becoming slashes.

| file | when |
|---|---|
| `client.g.ts` | always, even with no services |
| `db.g.ts` | when the package has at least one entity |
| `<entity>.db.g.ts` | per entity — the name is lower-cased whole, so `PosePreset` is `posepreset.db.g.ts` |

An entity gets a table only if a service named after it exists — `apptest.User`
needs `apptest.UserService`. calque does not generate that service; it is
another plugin's job. It reads it.

### `client.g.ts`

Types for the Connect clients, and the query descriptors that let a cache know
what a response contains.

```ts
export type UserServiceClient = C<typeof UserService>

export interface ServiceClient {
	readonly tenant: TenantServiceClient
	readonly user: UserServiceClient
}

export const queries = {
	["apptest.UserService"]: {
		pick: (v) => ({ case: "id", value: v.id }),
		refs: (v) => [...],
		rpc: { get: {...}, list: {...} },
	} satisfies QueryDescOf<typeof UserService>,
}
```

`pick` names a message's primary reference; `refs` names every way the row could
be looked up; `rpc[method].extract` pulls the entity out of that method's
response — `v` when the response *is* the entity, `v.items` when it wraps one.

Service properties are the service name minus `Service`, first letter
lower-cased. That is `LowerFirst`, not camelCase: `BTExecutorService` becomes
`bTExecutor`. It looks wrong and it is what the consuming code says.

### `db.g.ts`

The package's tables, collected.

```ts
export type Db = 
	& Tenant.Db
	& User.Db

export function schemas(){
	return {
		[Tenant.TableName]: Tenant.Schema,
		[User.TableName]: User.Schema,
	} as const
}
```

`schemas()` is what goes into Dexie's `version(n).stores(...)`.

### `<entity>.db.g.ts`

```ts
export const TableName = "apptest.User";
export const Schema = "&id,[alias+tenant.id]" as const;

export class TableService extends TableBase<Desc> implements Partial<UserServiceClient> {
	constructor(db: Db) { super(db, UserSchema); }

	_dehydrate(v: User): [Key, any] { ... }
	_hydrate(v: any): User { ... }

	get(req: MessageInitShape<typeof UserGetRequestSchema>): Promise<User> { ... }
}
```

`_dehydrate` and `_hydrate` convert the props that need converting — a uuid is
16 bytes on the wire and hyphenated text in the store, because IndexedDB cannot
index a byte array. They walk the entity's *lookups*, not all its props: a
conversion line exists for a prop that participates in an index.

`get` is a `switch` over the reference's `key` case, one arm per lookup. The
case labels are read out of the `<Entity>Ref` message's oneof by field number,
not computed — computing them is how a generator ends up querying a spelling
nothing declared.

`add`, `patch` and `erase` are emitted beside it, each rendered from its plan
in [`query`](../../query) — which is conformance item 2 closing: the
operations a table has are the operations the schema declared. `patch` holds
the version guard inside `_update`'s transaction (absent version
`InvalidArgument`, `<field>_force` drops it, mismatch `FailedPrecondition`
with nothing written); `erase` stamps or removes by what the schema says and
answers `Empty`; `add` mints a v4 key when the caller sent none, the same
choice the Go target makes. Their style is calque's own — async methods that
throw — because the predecessor never emitted them to reproduce.

Two shapes stay with hand-written code, each with a warning at generate time:
an op whose contract takes a hand shape (the apptest fixture's `Add` takes the
entity itself) is left to the hand-written client already serving it, and an
edge in a write resolves only through its target's primary-key ref — naming a
row by anything else inside a write would be a lookup wearing an assignment's
clothes.

## The Dexie schema string

Dexie describes a table with a mini-DSL, and this is the only place in calque
that knows its syntax.

| declaration | emitted |
|---|---|
| the key | `&id` |
| a unique field | `&alias` |
| a unique edge | `&tenant.id` |
| a unique index, one member | `&deviceId` |
| a unique index, several | `&[alias+tenant.id]` |

Built from `Entity.Keys()`, which is every unique element — so **every part is
marked `&`**, and a test asserts it. The brackets say how many members there are;
the `&` says the index is unique. They are separate axes, and
`protoc-gen-orm-ts` ran them together: it always bracketed and never marked
unique, which broke both directions at once.

- **A one-member index in compound syntax cannot be queried.** `[deviceId]`
  registers under that name, and `where({deviceId})` takes Dexie's single-key
  branch, which looks an index up by the name `deviceId`. Declared, unfindable.
- **A multi-member one was not unique.** Queryable — that branch searches by key
  path — but the constraint was gone.

Both are conformance item 3, reproduced under `compat: orm-ts` and fixed under
`compat: none`.

**A non-unique index is not emitted at all**, in either mode: it is not a lookup,
so it is not in `Keys()`. A query that expects it will table-scan and nothing
says so.

## `compat: orm-ts`

The default, and it changes exactly one thing: **how an index component is
spelled.** Under `orm-ts` it uses the prop's proto name; a stored row is a
protobuf-es message and carries the JSON name, so `&token_hash` is declared
against rows whose property is `tokenHash` and the index matches nothing.
IndexedDB declines to index an unresolvable key path rather than erroring, which
is why this stays latent until someone queries it.

It warns on stderr every time it generates, naming the entity, the prop, and
what to do:

```
calque: apptest.User: index component "token_hash" is stored as "tokenHash"; the index is
declared under a name no row has, so it is never used
	compat: orm-ts is reproducing protoc-gen-orm-ts here. Set dexie.compat: none to fix
	it — that changes the stored schema and needs a Dexie version bump.
```

The write methods inherit the split rather than escape it: `patch` and `erase`
resolve a secondary ref through the same value-spelled query paths a `get`
uses, so under `orm-ts` they ask Dexie for an index the schema string declared
under the proto name — a raw Dexie error where `compat: none` finds the row.
A store whose indexes are declared under names no row carries was never going
to write by them either; the fix is the same one, the version bump.

Two other reproduced bugs are often lumped in with this and are **not** gated on
`compat` — they happen either way, because the target does not read the setting:

- **a unique compound index is emitted without `&`.** Dexie has no unique form
  of one, so there is nothing else to emit. What `compat` decides is whether
  that stops the build (below), not what the string says.
- **`_dehydrate` writes an edge with no presence guard**, so an absent optional
  edge throws while dehydrating. Unconditional.

### `compat: none`, and `accept`

`compat: none` fixes the spelling. It also makes the backend strict, which on
any existing schema is the harder half: every constraint the store cannot hold
becomes an error rather than a warning, and a schema with one unique compound
index generates nothing at all.

`accept` names the shortfalls to keep warning about instead of refusing:

```yaml
dexie:
  compat: none
  accept:
    - binary_key   # a unique `bytes` field IndexedDB will not index
```

A list rather than a boolean, because a boolean also accepts the next shortfall,
of some other kind, that nobody has looked at. The kinds are
`unique_compound_index`, `partial_index`, `index_arity`,
`unorderable_index_member`, `binary_key`, `no_transactions`; a name that is not
one of them fails, listing the ones that are.

**Changing the spelling changes the stored schema**, so it needs a Dexie version
bump — and a Dexie version cannot be lowered. See [Migrating](../migrating.md).

## Runtime

Generated code imports one specifier, `@heojeongbo/calque-dexie` by default,
configurable with `ts.runtime`.

| package | |
|---|---|
| [`@heojeongbo/calque-runtime`](../../ts/packages/runtime) | types and codecs, no store dependency |
| [`@heojeongbo/calque-dexie`](../../ts/packages/dexie) | `TableBase` and the Dexie types; re-exports the runtime |

```sh
pnpm add @heojeongbo/calque-dexie dexie @bufbuild/protobuf @connectrpc/connect
```

`dexie`, `@bufbuild/protobuf` and `@connectrpc/connect` are peer dependencies —
your app already has them and the generated code has to agree with the copy it
has.

**The Go target has no equivalent, and that is not an omission.** Dexie is a thin
index API with no idea what a message is, so the dehydrate/hydrate/compare layer
has to live in a package; ent generates a typed client per entity, so on that side
the same code has somewhere to be and is emitted per entity instead. The
consequence is a version contract that exists here and not there — see
[the Go target's Runtime section](go.md#runtime).

### `TableBase`

`_query`, `_insert`, `_reconcile`, `_compare`, `_clone`, plus the `_dehydrate`
and `_hydrate` the generated subclass overrides.

`_reconcile` reports whether it wrote. `false` means the stored value was newer
or the same and nothing happened, so a cache written like this behaves:

```ts
const ok = await table._reconcile(v)
if (!ok) continue      // taken, as of runtime v0.2.0
```

It did not until v0.2.0: the comparison's result was discarded and the method
always resolved `true`, which was conformance item 5. Upgrading a consumer that
already had that branch makes it live for the first time.

This is the one calque version that can do that — see
[Versioning](../versioning.md), which is also where to look if you are wondering
why the runtime is on 0.2.0 while the plugin is on 0.6.0.

## Configuration

| key | default | |
|---|---|---|
| `runtime` | `@heojeongbo/calque-dexie` | the module generated code imports |
| `header` | `// Code generated by calque. DO NOT EDIT.` | first line of every file |
| `import_extension` | `""` | appended to relative imports — `.js` under NodeNext |

`import_extension` exists because the predecessor emitted `.ts` and the
consuming repository stripped it again with a regex over every generated file.
Emitting what is wanted removes the post-pass.

## Known gaps

- **Reads do not exclude erased rows.** `query.Plan.LiveOnly` is carried in
  the IR and this target does not consume it yet: a softly-erased row still
  answers a `get`, which is what the predecessor did. Consuming it is a
  behaviour change with its own diff.
- **There are no tests for the generated TypeScript.** The runtime packages
  have them — `TableBase` is exercised against a real IndexedDB through
  `fake-indexeddb`, and the write path against the memory store — but nothing
  runs a *generated* table yet; that harness is the conformance suite's
  runtime half, and it is on the roadmap by name.
- **`_dehydrate` writes an edge with no presence guard**, so an absent optional
  edge throws while dehydrating. Not gated on `compat`; it happens either way
  (conformance item 6, open).
