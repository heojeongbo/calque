# Extending

Two things can be added: a **target**, which is a language, and a **backend**,
which is a store. They are separate because the same language can speak to more
than one store, and the same store can be spoken to from more than one language.

Both are registered at composition time, in `cmd.Registry`:

```go
func Registry() *gen.Registry {
	return gen.NewRegistry().
		Target(ts.New()).
		Target(gotarget.New()).
		Target(service.New()).
		Backend(dexie.New()).
		Backend(entsql.New())
}
```

There is no config-driven loading of third-party plugins. Go's runtime plugin
support is Linux-only and requires an identical toolchain and identical build
flags, which is a worse contract than a `main` that imports what it wants.

So there are two ways in. **Fork**, add a line to `cmd.Registry`, build. Or
**keep your own main** and add the line there — `NewCmdRoot` takes a registry,
so nothing needs forking:

```go
package main

func main() {
	r := cmd.Registry().Target(mylang.New()).Backend(mystore.New())
	c := cmd.NewCmdRoot(r, os.Environ())
	if err := c.Run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "calque:", err)
		os.Exit(1)
	}
}
```

Twelve lines, and you inherit the plugin path, `calque config`, `calque
targets` and `calque version` with it. Point buf at your module instead of
calque's and the entry is otherwise identical.

Below that there is [`plugin.Serve`](../plugin), which is the request-in
response-out door and takes no command tree. Use it if you want neither.

## Adding a backend

A backend contributes no syntax. It contributes what the store can do and what
a value has to look like to be stored. Where a value lives in a record — the
store's own paths and spellings — stays the backend's private business, asked
concretely by the target that pairs with it; see
[target-specific backend questions](#target-specific-backend-questions).

```go
type Backend interface {
	Name() string
	Capabilities() Capabilities
	Configure(cfg *Config, section string) error
	Strict() bool
	Codec(p schema.Prop) (CodecName, error)
}
```

### `Name`

The value of `backend:` in the config, and the key of this backend's options
section. Lowercase, starting with a letter.

### `Capabilities`

Facts about the store, in the terms a schema is written in.

| field | asserts |
|---|---|
| `UniqueCompoundIndex` | uniqueness across more than one property is enforced |
| `PartialIndex` | only the rows matching a predicate can be indexed — what a unique index on a softly-erasing entity needs |
| `BinaryKey` | a byte string can be a key or an index member |
| `Transactions` | a read and a dependent write can be made atomic |
| `MaxIndexArity` | the widest compound index; `0` means no limit |
| `Codecs` | every `CodecName` this backend's runtime implements |

Answer honestly. These are what let calque refuse at generate time rather than
ship something that quietly does something else — the entry that earns the whole
type is `UniqueCompoundIndex`, because a document store answering `true` would
produce an index that exists and is not unique, and nothing would say so.

Codecs are named by the backend and implemented by the runtime adapter:
`identity`, `uuid-string`, `uuid-bytes`, `time-epoch-millis`, `time-native`,
`json`. Naming one you do not implement is an error at generate time, and the
message says it is a calque bug — because it is.

### `Strict`

Whether a capability shortfall stops generation. `true` for a store meant to
hold what the schema says. `false` only while reproducing an older generator, and
then temporarily; see [Migrating](migrating.md).

### `Accepts` — optional, and per kind

`Strict` is all-or-nothing, which is too coarse for a store that is a cache: a
unique compound index the store of record enforces is a real constraint, and a
backend that cannot mirror it should be able to say so forever without also
accepting the next shortfall of some other kind.

```go
func (b *Backend) Accepts(kind gen.ShortfallKind) bool
```

Implement it and `gen.Run` asks per kind instead of consulting `Strict`. Do not
implement it and nothing changes.

`gen.Accept` is the config side of it — a `[]string` that validates the names it
was given and answers per kind, so the twelve lines that refuse a misspelled one
are written once:

```go
type Options struct {
	Accept gen.Accept `yaml:"accept"`
}

// in Configure, after Claim:
if err := o.Accept.Validate("mystore"); err != nil {
	return err
}

func (b *Backend) Accepts(kind gen.ShortfallKind) bool { return b.opts.Accept.Accepts(kind) }
```

`Accepts` is optional. It is not on `gen.Backend` for the same reason `EntIdent`
is not: a store with no opinion should not have to answer.

The kinds are `unique_compound_index`, `partial_index`, `index_arity`,
`unorderable_index_member`, `binary_key` and `no_transactions`
(`gen.AllShortfallKinds`). An accepted shortfall is still reported on stderr on
every build.

### `Configure`

```go
func (b *Backend) Configure(cfg *gen.Config, section string) error {
	var o Options
	if err := gen.Claim(cfg, section, &o, (*Options).setDefaults); err != nil {
		return err
	}
	b.opts = o
	return nil
}
```

`Claim` decodes strictly, so a typo inside your section is loud. Not finding the
section is not an error — it means nobody configured you, and your defaults
stand.

It takes a pointer and not a value, and that is load-bearing: `calque config`
prints the *effective* settings by reading back what was decoded into, so a
default applied to a copy afterwards is one that command cannot see.

For an option with a fixed set of values, `gen.OneOf` is the rule three sections
were spelling three ways — the zero value means the default, and anything
unlisted is a typo rather than something nobody implemented yet:

```go
if _, err := gen.OneOf("mystore", "dialect", o.Dialect,
	DialectSQLite, DialectSQLite, DialectPostgres); err != nil {
	return err
}
```

### `Codec`

The transform a prop's value goes through on its way into the store.

`Codec` is a table, not a switch. Two rules are the same whatever store you are
— an edge is stored as its target's key, so its codec is the target's; a type
you do not name is stored as it arrives — and `gen.CodecTable` holds both, so
what is left for you to write is the facts:

```go
var codecs = gen.CodecTable{
	schema.TypeUUID:    gen.CodecUUIDString,
	schema.TypeTime:    gen.CodecTimeEpochMillis,
	schema.TypeJSON:    gen.CodecJSON,
	schema.TypeMessage: gen.CodecJSON,
}

func (b *Backend) Codec(p schema.Prop) (gen.CodecName, error) { return codecs.Codec(p), nil }
```

`StorePath` is the only place a prop's store name is decided, and it is worth
making it so rather than nearly so. The Dexie backend spent a while computing
edge paths twice — once here and once in its schema string — and the two agreed
only because every key in the corpus is `id`. If you render paths somewhere,
render the ones this returned.

```go
func (b *Backend) Codec(p schema.Prop) (gen.CodecName, error) {
	switch p.Type() {
	case schema.TypeUUID:
		return gen.CodecUUIDString, nil
	default:
		return gen.CodecIdentity, nil
	}
}
```

`gen.Run` asks it for every prop of every entity — **`s.Entities()`**, not
`s.Sources()`: an entity reachable only as an edge target is never emitted, but
a target still asks how its key is stored — and checks every answer against
your `Capabilities.Codecs`. Naming one you do not implement is an error saying
it is a calque bug, because it is.

Capability checking has already run by then, so an error from `Codec` is a bug
or a schema-specific limit your capability set was too coarse to state. Report
it; do not panic.

### Where a value lives is yours alone

There is no `StorePath` and no `Lower` on the interface, and there was. A
backend used to lower the schema into a neutral per-entity `Table` — a table
name, a primary key, indexes, a path per prop, an `Extra` bag — so a target
could read a store's decisions without knowing the store. No target ever did:
the questions worth asking turned out to be store-specific, and they are asked
the way [target-specific backend questions](#target-specific-backend-questions)
describes. Do not populate a neutral description of your store for a reader
that does not exist; expose what your target needs as a method on your backend,
where it can have the right type.

Inside your backend, compute each path once and render it everywhere. Keep it a
`schema.StorePath` — a sequence — until the last moment, so whether
`{"tenant", "id"}` renders as `tenant.id` or `tenant_id` is decided at the one
place you spell it; and build it with `schema.VisitProp` rather than a type
switch, so a new prop variant fails to compile here, which is the whole reason
the interface is sealed. The dexie backend's `storePath` is the shape to copy:
every key part and index member in its schema string is a rendering of that one
function, because two computations of one path is how an index gets declared
under a name no row carries.

### Register it

```go
Backend(mystore.New())
```

And a target has to accept it — add the name to that target's `Backends()`, or
have it return `nil`, which means any. Note that `nil` and `[]string{}` are
different: an empty slice accepts nothing.

## Adding a target

```go
type Target interface {
	Name() string
	Backends() []string
	Configure(cfg *Config, section string) error
	Emit(g *Generator) ([]File, error)
}
```

`Backends()` is the set of stores this target's runtime actually has an adapter
for. It is checked before anything is configured, so pairing a language with a
store it cannot speak to fails naming both — rather than emitting a package that
imports an adapter nobody wrote.

### A target with no store

Some output describes what may be asked for rather than where anything is kept —
a service contract, a client, a document. Such a target declares one more method
and takes no `backend`:

```go
// Storeless says this target emits nothing store-specific.
func (t *Target) Storeless() {}
```

`gen.Run` then skips backend resolution, capability checking and codec checking
for it, and `Backend()` on its `Generator` is nil. Naming a `backend` for a
storeless target is an error: it would claim the output depends on a store when
it does not.

It is an optional interface rather than a method on `Target` for the same reason
`ShortfallAccepter` is one on the backend side — a method every implementation
stubs out with `false` is not information.

`Emit` returns files whose names are paths relative to the plugin's output root.
Do **not** apply the entry's `out` yourself; `gen.Run` does it. Two targets
claiming the same path is an error naming both, not last-one-wins.

### What `Generator` gives you

| | |
|---|---|
| `Sources()` | the entities to emit, in stable order |
| `Schema()` | every entity, including ones reachable only as an edge target |
| `Backend()` | the paired backend, for a target-specific question |
| `Entry()` | this target's own config entry — its label, and its `out` |
| `Request()`, `Files()` | descriptors, for facts the schema does not carry |
| `Warnf(...)` | something worth saying that is not worth stopping for |
| `Diag()` | a schema problem only this target can see |
| `Step(done, total, what)` | progress, for a target with enough entities that one line at the end is not enough |

`Request()` and `Files()` **must not be used for names**. `schema.Names` is the
only source of those, and mixing the two is exactly the bug that motivated the
name types.

`Warnf` goes to stderr and cannot be silenced. `Diag()` is collected and becomes
an error at the end of the run — note *at the end*, after every file has been
rendered, so a target diagnostic fails the run rather than stopping the work.

### Reading the schema

```go
for _, e := range g.Sources() {
	e.FullName()      // "apptest.User"
	e.Key()           // the primary key; never nil after Build
	e.Version()       // optimistic-lock field, or nil
	e.Erased()        // soft-delete stamp, or nil
	e.Props()         // fields and edges, in field-number order
	e.Keys()          // every unique Elem — the lookups this entity supports
	e.Rpc().Has(schema.OpPatch)

	for _, p := range e.Props() {
		p.Names().Proto   // "device_id"  — identity, diagnostics, config
		p.Names().Value   // "deviceId"   — what a decoded message calls it
		p.Type()
		p.IsNullable()
		p.IsOptional()
	}
}
```

`Keys()` is the one to reach for when generating lookups: it is every unique
element, which is precisely the set of ways a row can be found, and it excludes
indexes marked `hidden`.

### Target-specific backend questions

If your target only works with one backend, ask it directly:

```go
backend, ok := g.Backend().(*mystore.Backend)
if !ok {
	return nil, fmt.Errorf("mylang: backend %q is not mystore", g.Backend().Name())
}
```

The assertion cannot fail — `Backends()` is enforced before `Emit` — but the
check says what went wrong if it ever does.

This is the right shape for a decision only one store can make. Do not push it
onto `gen.Backend`: a method every implementation stubs out makes "a second
backend" a claim rather than a fact.

## What is not a target

Some things a target looks like it could be, and cannot — or could be and will
not. They are written down because this is the page where someone has the idea,
and because a reason is cheaper to read than to rediscover.

**Anything that rewrites its input.** A plugin is handed a
`CodeGeneratorRequest`: descriptors, and `SourceCodeInfo` if the compiler sent
it. **Not the source text.** So a target can emit `.proto` — `service` does —
but it cannot *edit* one: comments survive only as far as `SourceCodeInfo`
carries them, and layout not at all. A tool that has to preserve the file it
was given is a source-to-source tool reading the files itself, and it is not a
calque target however much it looks like one. This is why there is no proto3
mirror target: the thing it would replace edits bytes at offsets, and no
plugin can be handed those bytes.

**A second Go backend.** ent is the runtime, whole. `predicate.Robot` and
`predicate.Run` are unrelated named types with no common method set, so the Go
target is ent-shaped end to end; Go over another store is a different target,
not this one with a different backend. See the note on
[target-specific backend questions](#target-specific-backend-questions).

**Dialect-divergent output from `entsql`.** A dialect is a capability fact —
`PartialIndex`, `MaxIndexArity` — and not a formatting one. The measured
deployment runs *one* ent schema against SQLite and Postgres, which is a
consumer arguing against divergence rather than for it.

**A SQL DDL target.** ent owns migration. Emitting DDL beside it would make two
sources of truth for one live physical schema, which is an operational hazard
rather than a feature.

**An OpenAPI or documentation target.** No consumer has asked. When one does,
the cheaper path is likely not a target at all:
[`ormcompat.Parse`](#reading-the-schema-from-your-own-plugin) hands any plugin
calque's schema without calque's output.

## Emitting

There is no formatter and no template engine. `internal/linew` is about forty
lines: a `P()` that writes a line, and a depth. `internal/tsw` and
`internal/prow` wrap it with the parts that are about a language rather than
about a line. Every target builds strings.

That is deliberate. calque's first job is to reproduce an existing generator's
output byte for byte, and a formatter would normalise away the trailing space in
`export type Db = ` and the two blank lines that a real committed file has. Once
you cannot produce a specific byte, you cannot prove the swap is a no-op.

The Go target uses `protogen.GeneratedFile`, which handles import management and
runs gofmt — appropriate there, because gofmt output *is* the specific bytes.

## Testing a backend

`gentest` is the contract, and running it is one call:

```go
func TestMyStore(t *testing.T) {
	gentest.Run(t, gentest.Case{
		Backend: mystore.New(),
		Paths:   map[string]schema.StorePath{"apptest.User.tenant": {"tenant_id"}},
		Codecs:  map[string]gen.CodecName{"apptest.User.date_updated": gen.CodecTimeEpochMillis},
		Extra:   map[string]map[string]any{"apptest.User": {"table": "user"}},
	})
}
```

`gentest.Contract` — which `Run` calls first — checks what every backend has to
hold whatever store it is: that its name can be written in a config, that it
configures from a document saying nothing about it, that it refuses an option it
does not know, that configuring twice says the same thing, that it lowers every
entity rather than every *emitted* entity, that every codec it chose is one its
`Capabilities` lists, and that it answers a store path for every prop in the
corpus. Every one of those is a rule this page states in prose, and until
`gentest` existed prose was all that held them: a backend could break all of them
and `go test ./...` would be green, which is how the third one came to ship with
no tests in its package at all.

The `Case` fields are the other half — not invariants but *this* store's
answers, written down. That is worth doing even where it feels like restating
the obvious. `grdb` spells `User`'s tenant edge `tenant_id` and `entsql` spells
it `user_tenant`; a comment in one of them claimed for months that they agreed,
and it went unnoticed for exactly as long as the two spellings lived in two files
nobody read together.

`gentest` is not `internal/`, because this page promises a backend can live in
your own module and a contract you cannot import is not one.

## Testing a target

Point the golden tests at your target. `target/ts/golden_test.go` compiles
`testdata/proto/valid/*.proto` in process and compares against committed output;
`UPDATE_GOLDEN=1 go test ./target/...` rewrites it.

There is no constructor for a `Generator`, on purpose: a target's test builds a
registry with one entry and calls `gen.Run`, the same way a build does. The
harness is `calquetest`, importable from outside this module, and it is the
same one calque's own targets use:

```go
req, err := calquetest.CompileRequest(ctx, []string{"testdata/proto"}, "", "myfixture.proto")
s, files, err := ormcompat.ParseFiles(req)
out, err := gen.Run(s, cfg, gen.NewRegistry().Target(mylang.New()).Backend(mystore.New()),
	gen.WithDescriptors(req, files))
calquetest.Golden(t, "testdata/golden", out)
```

`calquetest.Golden` is the whole golden protocol — byte compare, set equality,
`UPDATE_GOLDEN=1` to rewrite — so a new target's golden test is those five
lines and a fixture.

Handing a target a `Generator` you assembled yourself would skip resolution,
configuration and the unclaimed-section check — which is to say it would test
the target against a state `Run` never produces.

If you are replacing an existing generator, add a reference test like
`target/ts/reference_test.go`: it takes a proto root and an expected output tree
from environment variables and diffs every file, and skips when they are unset.
That keeps a private tree out of the repository while still gating on it.

## Reading the schema from your own plugin

Not every use of calque is a calque target. A plugin that already generates
something of its own — an OpenAPI document, a client, a migration — may want
calque's model of the schema without calque's output: the entities, their props,
edges and indexes, with the annotations read and validated.

`ormcompat` is that entry point, and it has two forms because there are two
things a plugin might be holding.

```go
// If you have the raw request:
s, err := ormcompat.Parse(req)              // req *pluginpb.CodeGeneratorRequest

// If you have already built a protogen.Plugin, which most Go plugins have:
s, err := ormcompat.ParseProtogen(p)        // p *protogen.Plugin
```

Both return the same `*schema.Schema` for the same input, and a test asserts it
(`ormcompat/protogen_test.go`) — including that a schema one refuses is refused
by the other with the same message. Which you call is about what you have, never
about what you get.

The split exists because of the `go_package` cost described in
[Architecture](architecture.md#protogen-is-a-cost-the-go-target-pays-alone).
`ParseProtogen` does not impose it: a caller who built a `protogen.Plugin` has
already paid it. `Parse` is for a caller who has not, and a proto tree generated
only for TypeScript is a real example of one.

From there you are in `schema`, which is documented in
[Reading the schema](#reading-the-schema) above — the same API a target sees, and
the same guarantee that `Sources()` is what to emit and `Schema()` is what to
understand.
