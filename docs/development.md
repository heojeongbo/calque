# Development

```sh
cd ts && pnpm install && cd ..

go test ./...
test -z "$(gofmt -l .)" && go vet ./...

cd ts && pnpm -r build && pnpm -r typecheck && pnpm -r test && pnpm check
```

Install first, and not only for the `pnpm` line: one Go test reaches across the
language boundary, and on a checkout without the workspace it says so and skips.
See [the conformance suite](#the-conformance-suite).

Build before typecheck: the packages resolve each other through `exports` that
point at gitignored `dist/`, so on a cold checkout nothing typechecks until
`pnpm -r build` (topological) has produced the runtime. A warm tree hides this
with stale artifacts, which is why CI runs the same order.

Two more before committing something that touches emission. The first catches
the case `go test` alone cannot — output that moved *and* a golden somebody
regenerated:

```sh
UPDATE_GOLDEN=1 go test ./target/... ./conformance/...
git add -A && git diff --cached --exit-code
```

Both writers: `conformance/` keeps a committed manifest per pair and rewrites it
under the same variable, so a run scoped to the targets leaves the second tree
unregenerated. And `git add` before the diff because `--exit-code` cannot see a
file that was newly emitted — it is untracked, so there is nothing to diff.

The second proves nothing under test reads the machine it runs on. calque takes
settings from `CALQUE_*`, and a test that inherited them would pass or fail
depending on whose shell it was:

```sh
env CALQUE_TS_HEADER=x CALQUE_DEXIE_COMPAT=none go test ./...
```

That is the whole suite. There is no protoc in the test path and no buf:
`calquetest` compiles `.proto` source in process with
[`bufbuild/protocompile`](https://github.com/bufbuild/protocompile), so a
checkout with a Go toolchain runs everything but one. The exception is
`tools/gen-conformance`'s drift guard, which shells out to protoc-gen-es and is
why the install is at the top of this page: without it that one test names the
missing plugin and skips, and in CI — where a skip would be a lie — it fails
instead.

One thing in there looks unnecessary and is not. `calquetest.Request` marshals
the request and unmarshals it again before handing it over. In process, an extension
resolved against a compiled-in type arrives as a typed value; over the wire from
real protoc it arrives as `dynamicpb`. Round-tripping makes the test path
identical to production — and without it a path that worked in tests panicked in
the field, once.

## What the tests are for

### Fixtures

`testdata/proto/valid/` is the corpus everything downstream runs against.
`apptest.proto` is deliberately shaped like a real schema: a uuid key, a required
edge, a nullable edge, a map, a version field, and a unique index spanning a
field and an edge. `apptest_svc.proto` is the service contract another plugin
would generate — calque does not emit it, but the TypeScript target reads it.
`erased.proto` and `naming.proto` cover soft delete and the case where a proto
name and a JSON name differ.

`testdata/proto/invalid/` is thirty-three files, each named after the mistake it makes.
A test asserts that the corpus and the table of expected messages are the same
set, so neither can drift: adding a fixture without an expectation fails, and so
does the reverse. The table is reproduced in
[docs/annotations.md](annotations.md), and a third test holds that page to the
other two — it claimed to be pinned for months while nothing read it, and had
drifted by three rows.

### Golden output

`target/ts/golden_test.go` and `target/gotarget/golden_test.go` compile the valid
corpus and compare byte for byte against `testdata/golden/` beside each.

```sh
UPDATE_GOLDEN=1 go test ./target/...
```

Read the diff before committing it. The whole value of a golden test is that it
notices things you did not mean — the Go one found two bugs the first time it
ran, both conditions that happened to be equivalent on the private tree the
reference test reads.

### Policy tests

`internal/policy` checks the shape of the repository rather than the behaviour of
any one part of it.

**`TestNoPanicInGenerationPaths`** walks the AST of every package outside
`ormopt/` (generated) and `tools/` (developer commands) and fails on a call to
`panic`. The point is not that panics are ugly: a type switch with a panicking
default keeps compiling when a variant is added, which is when it stops being
right. `VisitElem` and `ElemVisitor` exist so that situation is a build failure;
this test is what stops someone reaching for the panic anyway.

It has already caught a real one, in `gen/registry.go`, and the fix was to the
code rather than to the exemption list.

It also catches the *other* spelling — a call to something named `Must` or
`PanicIf`. That half exists because the first one could not see it: `panic(...)`
is an `*ast.Ident` and `z.Use[T].Must(ctx)` is an `*ast.SelectorExpr`, so a
commitment the test appeared to enforce could have been given up without the
test noticing. The exemption is not the spelling but when the call runs: a
package-level `var` initialiser runs at process start, before there is a
request to fail, so `var nameRE = regexp.MustCompile(...)` is legal and the
same call inside a function is not.

**`TestCliStaysInCmd`** fails if `lesomnus/xli` or `lesomnus/z` is imported
outside `cmd/`, `cmd/version/` or `main.go`. calque is a build-time plugin, so
what it imports lands in the go.mod of every repository that generates with it;
a CLI framework is worth that for the command tree and not for the extension
surface. Both are pre-1.0, so the question is not whether they move but what it
costs, and confined to one package the answer is one package.

**`TestGeneratedCodeIsMarked`** checks that every committed `.pb.go` says it is
generated, since the point of committing generated code is that a reader can
tell.

### Drift tests

`internal/entname` holds a copy of ent's acronym list — the thing that makes
`device_id` into `DeviceID` rather than `DeviceId`. A test parses ent's own
`func.go` out of the module cache and fails if the two have diverged, so the copy
cannot quietly go stale under a dependency bump. It reads the *newest* ent the
cache holds, and a second test pins that ordering: these paths sort as strings,
and as strings `v0.14.9` comes after `v0.14.10`, so the obvious spelling reads
the release before the change it exists to notice.

`ormopt/` is committed generated code, and two tests hold it down from different
sides. `ormopt/drift_test.go` compares it to the `.proto` by shape — field
numbers, names, kinds — which catches an annotation edited without rerunning the
tool. `tools/gen-ormopt` compares it byte for byte to what the tool emits today,
which catches the other direction: protoc-gen-go is pinned by go.mod's `tool`
directive, so bumping `google.golang.org/protobuf` writes different bytes for
identical shapes, and the shape test would go on passing over a stale package.

### The conformance suite

`conformance/` applies every generate-time check to a target×backend pair.
`ts/packages/conformance` takes what that emits and runs it: the generated
tables, over Dexie and over the reference store, through the checks
docs/conformance.md names.

Its `generated/` tree is committed and regenerated with:

```sh
go run ./tools/gen-conformance
```

which runs calque and protoc-gen-es over the corpus. A drift test in
`tools/gen-conformance` holds the committed tree to what the tool produces, so
the suite cannot go on passing against an emitter nobody ships. That test is
the one place a Go test needs the ts workspace installed, because half the
tree it checks is protoc-gen-es's. Without `cd ts && pnpm install` it names the
missing plugin and skips; under `CI` it fails instead, because there a missing
plugin means the install broke rather than that there is nothing to check. The
tool itself never skips — `go run ./tools/gen-conformance` on a checkout without
the workspace exits non-zero rather than emptying the tree.

### Reference tests

The gate that matters most cannot live in the repository, because it is a
private proto tree and a private output tree. So it is environment-gated and
skips when unset:

```sh
CALQUE_REFERENCE_PROTO=~/app/proto \
CALQUE_REFERENCE_OUTPUT=~/app/src \
go test ./target/ts/ -run Reference -v
```

| variable | |
|---|---|
| `CALQUE_REFERENCE_PROTO` | the proto root to compile |
| `CALQUE_REFERENCE_OUTPUT` | the committed TypeScript to compare against |
| `CALQUE_REFERENCE_GO` | the committed Go to compare against |
| `CALQUE_REFERENCE_INCLUDE` | extra import paths, colon-separated |
| `CALQUE_REFERENCE_PARAM` | the plugin parameter string, for the Go target's protogen flags |

`CALQUE_REFERENCE_` is reserved: the config reader treats a `CALQUE_*` name
nothing answers to as a typo and says so, and these five are calque's own, not a
misspelt setting. See [Configuration](configuration.md#the-environment).

Nothing is copied in. `ormcompat/reference_test.go` checks that the annotations
parse; `target/ts/reference_test.go` and `target/gotarget/reference_test.go`
check that the output is byte-identical.

This is where several of the interesting bugs came from. A fixture cannot tell
you that services are ordered by dependency rather than by path, that `queries`
is in service order while `db.g.ts` is in entity order, that an `rpc` entry is
four lines rather than one, or that Go output is per proto file rather than per
entity — all four were found by pointing the generator at a tree that had 13
entities in 13 files and comparing.

The goldens catch the opposite kind. A real tree is uniform in ways a fixture
does not have to be, and a condition that is equivalent on it stays wrong
quietly: every entity there has a service and every edge target declares
`patch`, so two conditions that are not the same condition looked like they
were. Run both.

## Layout

| | |
|---|---|
| `proto/calque/orm/` | the vendored annotation vocabulary |
| `ormopt/` | its generated Go, committed |
| `ormcompat/` | annotations to schema specs |
| `schema/` | the neutral IR: entities, props, indexes, names, diagnostics |
| `config/` | `calque.yaml`: the document, its sections, and the `opt=` overrides. The only package that reads YAML |
| `gen/` | the generator core: `Target`, `Backend`, capabilities, output |
| `backend/dexie/`, `backend/entsql/`, `backend/grdb/` | storage decisions |
| `gentest/` | the contract every backend has to meet, and where one writes down its own answers |
| `target/ts/`, `target/gotarget/`, `target/service/`, `target/swifttarget/` | emission |
| `internal/policy/` | checks about the shape of the repository, not its behaviour |
| `internal/linew/` | the line writer every emitter uses. Changing it changes three generators' output |
| `internal/tsw/` | TypeScript's half: a name's first letter, and a string literal |
| `internal/prow/` | `.proto`'s half: a string literal, a field line, a comment |
| `internal/swiftw/` | Swift's half: four-space depth, and a string literal |
| `internal/entname/` | ent's casing, copied and pinned |
| `calquetest/` | in-process proto compilation and the golden protocol, importable by an out-of-tree target |
| `plugin/` | the protoc-plugin boundary: a request in, a response out |
| `cmd/` | the command tree, and the only place xli and z may be imported |
| `tools/` | developer commands; `gen-ormopt` regenerates the vocabulary's Go |
| `ts/` | the runtime packages, and the suite that runs what calque emits |

## Conventions

**No formatter in the emission path.** The TypeScript target writes strings,
because reproducing an existing generator byte for byte means reproducing the
trailing space in `export type Db = ` and the three consecutive blank lines a
real committed file has. A formatter would normalise those away, and then you
could no longer prove a swap is a no-op. The Go target uses
`protogen.GeneratedFile`, where gofmt output *is* the target bytes.

**Diagnostics are about the schema.** Lower case, no trailing punctuation, and
they talk about what the user wrote rather than about calque. A hint, when there
is one, says what to do.

**Commit messages say why.** The diff already says what.

## Releasing

The npm packages are published from `ts/`, with `publishConfig.registry` pinned
to `registry.npmjs.org` so a publish cannot silently land in a private registry
a developer happens to be logged into:

```sh
cd ts
pnpm -r build
pnpm release:runtime:dry     # then without :dry
pnpm release:dexie:dry
pnpm release:memory:dry
```

Runtime before the adapters, and with **pnpm** rather than npm. `calque-dexie`
and `calque-memory` depend on `calque-runtime` as `workspace:0.1.0`, and
`pnpm publish` is what rewrites that into a real version range on the way out —
`npm publish` would upload the `workspace:` protocol verbatim and produce a
package nobody can install. The failure is silent until someone tries.

Every adapter the plugin's registry can name must be on npm: generated code
imports the paired backend's package by default, so a registered backend whose
adapter was never published is a 404 in somebody's install.

`with-env.sh` refuses to run without `ts/.env` and `ts/.npmrc`, both gitignored:
the first holds `NPM_TOKEN` and the second is what points npm at
registry.npmjs.org. Copy them from the `.example` files.

The plugin itself is a Go module; a release is a tag.
