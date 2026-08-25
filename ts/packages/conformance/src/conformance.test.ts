import "fake-indexeddb/auto";

import { MemDb, type TableSchema } from "@heojeongbo/calque-memory";
import Dexie from "dexie";
import { IDBFactory } from "fake-indexeddb";
import * as dexieErasedPb from "../generated/dexie/erased_svc_pb";
import * as dexieErased from "../generated/dexie/erasedtest/db.g";
import * as dexieNamingPb from "../generated/dexie/naming_svc_pb";
import * as dexieNaming from "../generated/dexie/namingtest/db.g";
import * as compatNamingPb from "../generated/dexie-compat/naming_svc_pb";
import * as compatNaming from "../generated/dexie-compat/namingtest/db.g";
import * as memErasedPb from "../generated/memory/erased_svc_pb";
import * as memErased from "../generated/memory/erasedtest/db.g";
import * as memNamingPb from "../generated/memory/naming_svc_pb";
import * as memNaming from "../generated/memory/namingtest/db.g";

import { type AdapterUnderTest, runErased, runNaming } from "./harness";

/**
 * The Dexie adapter, over fake-indexeddb: a fresh factory per open, so one
 * test's rows are never another's.
 *
 * The schema map generated code hands `version().stores()` is exactly what
 * the adapter passes through — that string is the whole of what calque tells
 * this store, so a bug in it shows up here as a lookup that finds nothing.
 */
const dexie: AdapterUnderTest = {
	name: "dexie",
	open(schemas) {
		const db = new Dexie("conformance", { indexedDB: new IDBFactory() });
		db.version(1).stores(schemas as Record<string, string>);
		return db;
	},
};

/** The reference store: a Map per table, and every constraint checked. */
const memory: AdapterUnderTest = {
	name: "memory",
	open(schemas) {
		return new MemDb(schemas as Record<string, TableSchema>);
	},
};

/**
 * The suite, run once per store over the same corpus and the same checks.
 *
 * What differs between the two directories under `generated/` is what the
 * backend decided; what is asserted below is what every backend has to agree
 * about. That is the whole claim docs/conformance.md makes, executed.
 */
runErased(dexie, {
	schemas: dexieErased.schemas(),
	tables: (db) => ({
		holder: new dexieErased.DbService["erasedtest.Holder"](
			db as never,
		) as never,
		credential: new dexieErased.DbService["erasedtest.Credential"](
			db as never,
		) as never,
	}),
	desc: dexieErasedPb,
});

runErased(memory, {
	schemas: memErased.schemas(),
	tables: (db) => ({
		holder: new memErased.DbService["erasedtest.Holder"](db as never) as never,
		credential: new memErased.DbService["erasedtest.Credential"](
			db as never,
		) as never,
	}),
	desc: memErasedPb,
});

// Item 4, both ways round: with the spelling fixed the lookup finds the row,
// and under the reproduced compatibility mode it does not -- measured rather
// than asserted, because measuring it is what the two live instances needed.
runNaming(
	dexie,
	{
		schemas: dexieNaming.schemas(),
		tables: (db) => ({
			device: new dexieNaming.DbService["namingtest.Device"](
				db as never,
			) as never,
		}),
		desc: dexieNamingPb,
	},
	true,
);

runNaming(
	{ ...dexie, name: "dexie(compat: orm-ts)" },
	{
		schemas: compatNaming.schemas(),
		tables: (db) => ({
			device: new compatNaming.DbService["namingtest.Device"](
				db as never,
			) as never,
		}),
		desc: compatNamingPb,
	},
	false,
);

runNaming(
	memory,
	{
		schemas: memNaming.schemas(),
		tables: (db) => ({
			device: new memNaming.DbService["namingtest.Device"](
				db as never,
			) as never,
		}),
		desc: memNamingPb,
	},
	true,
);
