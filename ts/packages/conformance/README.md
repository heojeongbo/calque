# calque-conformance

Runs calque-generated TypeScript. Not compiles it, not compares it to a
golden — runs it, against every store, through the checks
[docs/conformance.md](../../../docs/conformance.md) names.

The distinction is the whole point. A golden proves what was emitted; it
cannot notice that a read corrupts the store it read from, that a patch
overwrites the fields nobody sent, or that an edge can never be re-pointed
because the value it builds dies three layers down in `clone()`. All three
were real, all three passed every gate calque had, and all three would have
failed here on the first run.

```
generated/          what calque and protoc-gen-es emit, committed
  dexie/            the fixed spelling
  dexie-compat/     the predecessor's, reproduced
  memory/           the reference store
src/harness.ts      the checks, written once
src/conformance.test.ts   one adapter per store, wired to them
```

`generated/` comes from `go run ./tools/gen-conformance` and a Go test holds
it current — so the code this suite runs is the code calque emits today, and
neither can drift without the other saying so.

A third store joins by implementing `AdapterUnderTest`: a name and a way to
open a database from the generated `schemas()` map. Nothing else. That is
what "the suite is written once against the contract and run against every
backend" was always supposed to mean.
