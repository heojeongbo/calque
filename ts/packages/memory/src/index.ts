/**
 * The in-memory backend runtime for calque-generated code.
 *
 * It re-exports `@heojeongbo/calque-runtime`, so generated code needs exactly
 * one import specifier — the same six-symbol contract every backend's package
 * honours. What is underneath is a `Map` per table and a write queue: the
 * reference store, for tests and for the conformance suite, where the point is
 * that everything is checked rather than that anything is fast.
 */
export * from "@heojeongbo/calque-runtime";
export type { DbOf, EntityOf, TableIndex, TableSchema, ValueOf } from "./db";
export { MemDb, TableBase } from "./db";
