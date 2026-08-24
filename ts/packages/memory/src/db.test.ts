import type { DescMessage } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it } from "vitest";

import { type DbOf, MemDb, TableBase } from "./db";

// A hand-rolled stand-in for a protoc-gen-es descriptor. The real one carries
// far more, but TableBase only ever reads typeName and hands the descriptor to
// `clone`, which the subclass below overrides past.
const RowSchema = { typeName: "test.Row" } as unknown as DescMessage;

type Row = {
	$typeName: "test.Row";
	id: string;
	alias: string;
	tenant?: { id: string };
	version: number;
};

/**
 * The shape a generated table has: dehydrate to a key plus a row, hydrate
 * back, compare by version — and look rows up the way the memory backend's
 * generated code does, through _get and _find.
 */
class Rows extends TableBase<DescMessage> {
	protected override _dehydrate(v: Row): [string, unknown] {
		return [v.id, { ...v }];
	}

	protected override _hydrate(v: unknown): Row {
		return v as Row;
	}

	protected override _versioned(): boolean {
		return true;
	}

	override _compare(a: Row, b: Row): number {
		return a.version - b.version;
	}

	protected override _clone(v: never): never {
		return { ...(v as Row) } as never;
	}

	async put(v: Row): Promise<boolean> {
		return this._reconcile(v as never);
	}

	async add(v: Row): Promise<string> {
		return (await this._insert(v as never)) as string;
	}

	async read(id: string): Promise<Row> {
		return (await this._get(id)) as unknown as Row;
	}

	async bySlug(alias: string, tenant: string): Promise<Row> {
		return (await this._find({ alias, "tenant.id": tenant })) as unknown as Row;
	}

	async update(id: string, fn: (v: Row) => Row): Promise<Row> {
		return (await this._update(id, fn as never)) as unknown as Row;
	}

	async remove(id: string): Promise<void> {
		return this._delete(id);
	}

	async removeBy(q: Record<string, unknown>): Promise<void> {
		return this._delete(q);
	}
}

function row(id: string, alias: string, version: number, tenant?: string): Row {
	return {
		$typeName: "test.Row",
		id,
		alias,
		version,
		...(tenant === undefined ? {} : { tenant: { id: tenant } }),
	};
}

describe("TableBase over the memory store", () => {
	let db: DbOf<DescMessage>;
	let rows: Rows;

	beforeEach(() => {
		db = new MemDb({
			"test.Row": {
				key: "id",
				indexes: [{ paths: ["alias", "tenant.id"], unique: true }],
			},
		});
		rows = new Rows(db, RowSchema);
	});

	it("writes and reads a row back", async () => {
		await rows.put(row("a", "first", 1));
		expect((await rows.read("a")).alias).toBe("first");
	});

	it("finds a row by a nested index path", async () => {
		await rows.put(row("a", "first", 1, "t1"));
		expect((await rows.bySlug("first", "t1")).id).toBe("a");
	});

	it("says not found rather than answering undefined", async () => {
		await expect(rows.read("nope")).rejects.toMatchObject({
			code: Code.NotFound,
		});
		await expect(rows.bySlug("nope", "t1")).rejects.toMatchObject({
			code: Code.NotFound,
		});
	});

	// Conformance item 3: the constraint the predecessor's schema string
	// silently dropped, held by the reference store.
	it("enforces a unique compound index", async () => {
		await rows.put(row("a", "slug", 1, "t1"));
		await expect(rows.add(row("b", "slug", 1, "t1"))).rejects.toMatchObject({
			code: Code.AlreadyExists,
		});
	});

	it("does not collide on an absent tuple component", async () => {
		await rows.put(row("a", "slug", 1));
		await rows.put(row("b", "slug", 1));
		expect((await rows.read("b")).alias).toBe("slug");
	});

	it("refuses inserting an existing key", async () => {
		await rows.add(row("a", "first", 1));
		await expect(rows.add(row("a", "again", 2))).rejects.toMatchObject({
			code: Code.AlreadyExists,
		});
	});

	// Conformance item 5: a stale write is refused, and the caller is told.
	it("keeps the newer value and reports which one that was", async () => {
		expect(await rows.put(row("a", "first", 2))).toBe(true);
		expect(await rows.put(row("a", "stale", 1))).toBe(false);
		expect((await rows.read("a")).alias).toBe("first");
		expect(await rows.put(row("a", "newer", 3))).toBe(true);
		expect((await rows.read("a")).alias).toBe("newer");
	});

	it("refuses a table nobody declared", async () => {
		const stray = new Rows(db, {
			typeName: "test.Stray",
		} as unknown as DescMessage);
		await expect(stray.read("a")).rejects.toSatisfy(
			(e) => e instanceof ConnectError && e.code === Code.Internal,
		);
	});

	// Conformance item 5's write half: the guard runs inside the write, a
	// refusal writes nothing, and the caller hears about it.
	it("updates atomically, and a guard that throws writes nothing", async () => {
		await rows.put(row("a", "first", 1));

		const updated = await rows.update("a", (v) => ({ ...v, alias: "second" }));
		expect(updated.alias).toBe("second");
		expect((await rows.read("a")).alias).toBe("second");

		await expect(
			rows.update("a", () => {
				throw new ConnectError("stale", Code.FailedPrecondition);
			}),
		).rejects.toMatchObject({ code: Code.FailedPrecondition });
		expect((await rows.read("a")).alias).toBe("second");

		await expect(rows.update("nope", (v) => v)).rejects.toMatchObject({
			code: Code.NotFound,
		});
	});

	it("deletes by key and by query, and NotFound when neither is there", async () => {
		await rows.put(row("a", "first", 1, "t1"));
		await rows.remove("a");
		await expect(rows.read("a")).rejects.toMatchObject({ code: Code.NotFound });
		await expect(rows.remove("a")).rejects.toMatchObject({
			code: Code.NotFound,
		});

		await rows.put(row("b", "second", 1, "t2"));
		await rows.removeBy({ alias: "second", "tenant.id": "t2" });
		await expect(rows.read("b")).rejects.toMatchObject({ code: Code.NotFound });
	});

	it("refuses a query with an undefined component", async () => {
		// An undefined value means an encoder upstream rejected the input -- a
		// malformed uuid answers undefined -- and matching it against absent
		// paths would return an arbitrary row instead of an error.
		await rows.put(row("a", "first", 1));
		await expect(
			rows.bySlug("first", undefined as unknown as string),
		).rejects.toMatchObject({ code: Code.InvalidArgument });
		// The same guard holds on the write paths, where matching an absent
		// path would modify an arbitrary row rather than misread one.
		await expect(rows.removeBy({ alias: undefined })).rejects.toMatchObject({
			code: Code.InvalidArgument,
		});
	});

	it("accepts the as-const schema literal the generator emits", () => {
		// schemas() in generated db.g.ts returns `{ ... } as const`, whose
		// arrays are readonly tuples. The constructor's types must take them,
		// or every consumer of the generated code fails to compile.
		const literal = {
			"test.Row": {
				key: "id",
				indexes: [{ paths: ["alias", "tenant.id"], unique: true }],
			},
		} as const;
		expect(new MemDb(literal)).toBeInstanceOf(MemDb);
	});
});

/**
 * The generated _hydrate mutates its argument in place -- it re-spells uuid
 * text back into bytes -- which is safe over IndexedDB only because IndexedDB
 * clones on every read. This table mimics that mutation so the suite holds the
 * reference store to the same contract: a read must never corrupt what is
 * stored.
 */
class MutatingRows extends TableBase<DescMessage> {
	protected override _dehydrate(v: Row): [string, unknown] {
		return [v.id, { ...v }];
	}

	protected override _hydrate(v: unknown): Row {
		const row = v as Record<string, unknown>;
		// The shape of `v.id = uuid.str_u8(v.id)`: replace a stored component
		// with a different representation, in place.
		row.alias = new TextEncoder().encode(String(row.alias));
		return v as Row;
	}

	protected override _clone(v: never): never {
		return { ...(v as Row) } as never;
	}

	async add(v: Row): Promise<string> {
		return (await this._insert(v as never)) as string;
	}

	async read(id: string): Promise<Row> {
		return (await this._get(id)) as unknown as Row;
	}
}

describe("a mutating _hydrate cannot corrupt the store", () => {
	let rows: MutatingRows;

	beforeEach(() => {
		const db = new MemDb({
			"test.Row": {
				key: "id",
				indexes: [{ paths: ["alias", "tenant.id"], unique: true }],
			},
		});
		rows = new MutatingRows(db, RowSchema);
	});

	it("reads the same row twice and gets the same answer", async () => {
		await rows.add(row("a", "first", 1, "t1"));
		const first = await rows.read("a");
		const second = await rows.read("a");
		expect(second.alias).toEqual(first.alias);
	});

	it("still enforces uniqueness after a read hydrated the row", async () => {
		await rows.add(row("a", "slug", 1, "t1"));
		await rows.read("a");
		await expect(rows.add(row("b", "slug", 1, "t1"))).rejects.toMatchObject({
			code: Code.AlreadyExists,
		});
	});
});
