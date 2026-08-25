import { clone, type DescMessage, type MessageShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { type Key, unsafe } from "@heojeongbo/calque-runtime";

type V_<Desc extends DescMessage> = MessageShape<Desc>;

/**
 * A dehydrated value: what is actually stored.
 *
 * The same split the Dexie adapter makes, because it is the one genuinely
 * store-neutral idea: a message is hydrated, a row is not, and the generated
 * `_dehydrate`/`_hydrate` pair is the border crossing.
 */
type E_<Desc extends DescMessage> = Omit<V_<Desc>, "$typeName" | "$unknown">;

export type ValueOf<Desc extends DescMessage> = V_<Desc>;
export type EntityOf<Desc extends DescMessage> = E_<Desc>;
// The parameter is unused here and is part of the contract anyway: every
// backend's package exports DbOf<Desc>, so generated code names one type
// whatever store is underneath. A store whose handle does depend on the
// descriptor -- Dexie's does -- uses it.
// biome-ignore lint/correctness/noUnusedVariables: the six-symbol runtime contract
export type DbOf<Desc extends DescMessage> = MemDb;

/**
 * One index over a dehydrated row.
 *
 * The arrays are readonly because the generator declares schemas `as const`:
 * a mutable array type here would refuse exactly the literals the generated
 * `schemas()` returns.
 */
export interface TableIndex {
	/** Paths into the row, in declaration order — `"alias"`, `"tenant.id"`. */
	readonly paths: readonly string[];
	readonly unique: boolean;
}

/** What the generator declares for one table: its key path and its indexes. */
export interface TableSchema {
	readonly key: string;
	readonly indexes: readonly TableIndex[];
}

/**
 * The in-memory database: a `Map` per table, and a write queue that stands in
 * for transactions.
 *
 * This is the reference store. It exists so generated tables can run — and be
 * tested — in plain Node with nothing installed, and so the conformance suite
 * has semantics to compare every other store against. Reads scan; nothing is
 * fast; everything is checked.
 */
export class MemDb {
	private readonly stores = new Map<string, Store>();
	private tail: Promise<unknown> = Promise.resolve();

	constructor(schemas: Record<string, TableSchema>) {
		for (const [name, schema] of Object.entries(schemas)) {
			this.stores.set(name, new Store(name, schema));
		}
	}

	/** _store finds a table, and says which one is missing when it is. */
	_store(name: string): Store {
		const s = this.stores.get(name);
		if (s === undefined) {
			throw new ConnectError(
				`${name}: no such table; was it in the schemas() this MemDb was opened with?`,
				Code.Internal,
			);
		}
		return s;
	}

	/**
	 * _tx runs fn after every earlier write has settled, which is all the
	 * atomicity a single-process store needs: writes are serialized, so a
	 * read-compare-write in one _tx cannot interleave with another.
	 */
	_tx<T>(fn: () => T | Promise<T>): Promise<T> {
		const run = this.tail.then(fn, fn);
		this.tail = run.catch(() => undefined);
		return run;
	}
}

/** One table's rows and constraints. */
class Store {
	private readonly rows = new Map<Key, Record<string, unknown>>();

	constructor(
		private readonly name: string,
		readonly schema: TableSchema,
	) {}

	/**
	 * get and find answer with a structured clone, never the stored object.
	 *
	 * The generated `_hydrate` mutates its argument in place — it re-spells
	 * uuid text back into bytes — and handing it the Map's own row would let
	 * one read corrupt the store: the second read of the same row would throw,
	 * lookups would miss, and unique enforcement would silently stop seeing
	 * the row. IndexedDB clones on every read, which is the only reason the
	 * byte-identical Dexie path never had to think about this; the reference
	 * store has to do it on purpose.
	 */
	get(k: Key): Record<string, unknown> | undefined {
		const row = this.rows.get(k);
		return row === undefined ? undefined : structuredClone(row);
	}

	find(q: Record<string, unknown>): Record<string, unknown> | undefined {
		for (const row of this.rows.values()) {
			let hit = true;
			for (const [path, want] of Object.entries(q)) {
				if (!eq(at(row, path), want)) {
					hit = false;
					break;
				}
			}
			if (hit) return structuredClone(row);
		}
		return undefined;
	}

	add(k: Key, row: Record<string, unknown>): void {
		if (this.rows.has(k)) {
			throw new ConnectError(
				`${this.name}: already exists`,
				Code.AlreadyExists,
			);
		}
		this.enforce(row, undefined);
		this.rows.set(k, row);
	}

	put(k: Key, row: Record<string, unknown>): void {
		this.enforce(row, k);
		this.rows.set(k, row);
	}

	delete(k: Key): boolean {
		return this.rows.delete(k);
	}

	/** deleteBy removes the first row a query matches, and says whether one did. */
	deleteBy(q: Record<string, unknown>): boolean {
		for (const [k, row] of this.rows.entries()) {
			let hit = true;
			for (const [path, want] of Object.entries(q)) {
				if (!eq(at(row, path), want)) {
					hit = false;
					break;
				}
			}
			if (hit) return this.rows.delete(k);
		}
		return false;
	}

	/**
	 * enforce refuses a row that would collide with another on a unique index.
	 *
	 * A tuple with an absent component collides with nothing: an optional edge
	 * nobody set is not a value two rows share. This is the constraint the
	 * predecessor's Dexie schema silently dropped — conformance item 3 — held
	 * here by the reference store, loudly.
	 */
	private enforce(row: Record<string, unknown>, self: Key | undefined): void {
		for (const idx of this.schema.indexes) {
			if (!idx.unique) continue;

			const tuple = idx.paths.map((p) => at(row, p));
			if (tuple.some((v) => v === undefined)) continue;

			for (const [k, other] of this.rows.entries()) {
				if (self !== undefined && k === self) continue;
				if (idx.paths.every((p, i) => eq(at(other, p), tuple[i]))) {
					throw new ConnectError(
						`${this.name}: unique index [${idx.paths.join("+")}] already holds this value`,
						Code.AlreadyExists,
					);
				}
			}
		}
	}
}

/** at reads a dotted path out of a row. */
function at(row: unknown, path: string): unknown {
	let v = row;
	for (const seg of path.split(".")) {
		if (v === undefined || v === null || typeof v !== "object") {
			return undefined;
		}
		v = (v as Record<string, unknown>)[seg];
	}
	return v;
}

/** eq compares two stored components: primitives by value, bytes by content. */
function eq(a: unknown, b: unknown): boolean {
	if (a === b) return true;
	if (a instanceof Uint8Array && b instanceof Uint8Array) {
		return a.length === b.length && a.every((x, i) => x === b[i]);
	}
	return false;
}

/**
 * The base every generated table extends.
 *
 * The surface is the Dexie adapter's, minus the Dexie: the same generated
 * `_dehydrate`/`_hydrate`/`_compare` overrides drive it, `_insert` and
 * `_reconcile` keep their contracts — a stale write is refused and the caller
 * is told — and the lookups are `_get` and `_find`, which is what the memory
 * backend's generated code calls instead of handing Dexie a closure.
 */
export class TableBase<Desc extends DescMessage = DescMessage> {
	protected readonly _db: MemDb;
	readonly _schema: Desc;

	constructor(db: DbOf<Desc>, schema: Desc) {
		this._db = db;
		this._schema = schema;
	}

	get _typeName(): V_<Desc>["$typeName"] {
		return this._schema.typeName;
	}

	private get _table(): Store {
		return this._db._store(this._typeName);
	}

	protected _err(msg: string, code: Code): ConnectError {
		return new ConnectError(`${this._typeName}: ${msg}`, code);
	}

	// Generated subclasses override these. They are stubs rather than abstract
	// so that TableBase can be instantiated generically, which is what a
	// consumer does when it builds one table per entity from a map.
	protected _dehydrate(_v: V_<Desc>): [Key, unknown] {
		throw new Error("virtual function not implemented");
	}

	protected _hydrate(_v: unknown): V_<Desc> {
		throw new Error("virtual function not implemented");
	}

	protected _versioned(): boolean {
		return false;
	}

	/**
	 * Compare two values by their version, not by their contents. It assumes
	 * the two name the same row.
	 */
	_compare(_a: V_<Desc> | E_<Desc>, _b: V_<Desc> | E_<Desc>): number {
		return -1;
	}

	protected _clone(v: V_<Desc>): V_<Desc> {
		return clone(this._schema, v);
	}

	private _makeDehydrated(v: V_<Desc>): [Key, Record<string, unknown>] {
		const copy = this._clone(v);
		const res = this._dehydrate(copy);
		const row = res[1] as Record<string, unknown>;
		unsafe.rm(row, "$typeName");
		unsafe.rm(row, "$unknown");
		return [res[0], row];
	}

	/** _get reads one row by primary key, and not finding it is an error. */
	async _get(k: Key): Promise<V_<Desc>> {
		const row = this._table.get(k);
		if (row === undefined) throw this._err("not found", Code.NotFound);
		return this._hydrate(row);
	}

	/**
	 * _checkQuery refuses a query with an undefined component, on every path
	 * that takes one — a read, an update, a delete. An undefined value means
	 * an encoder upstream rejected the input — a malformed uuid answers
	 * undefined — and matching it against absent paths would return, or
	 * worse write to, an arbitrary row instead of the error the caller
	 * needs.
	 */
	private _checkQuery(q: Record<string, unknown>): void {
		for (const [path, want] of Object.entries(q)) {
			if (want === undefined) {
				throw this._err(`invalid ${path}`, Code.InvalidArgument);
			}
		}
	}

	/** _find reads one row by a query object keyed with store paths. */
	async _find(q: Record<string, unknown>): Promise<V_<Desc>> {
		this._checkQuery(q);
		const row = this._table.find(q);
		if (row === undefined) throw this._err("not found", Code.NotFound);
		return this._hydrate(row);
	}

	async _insert(v: V_<Desc>): Promise<Key> {
		const [k, row] = this._makeDehydrated(v);
		await this._db._tx(() => this._table.add(k, row));
		return k;
	}

	/**
	 * Write a value, keeping whichever of the two is newer, and report which
	 * one that was — the same contract the Dexie adapter has held since its
	 * v0.2.0: the comparison and the write are one _tx, and the answer the
	 * comparison produced is the answer the caller gets.
	 */
	async _reconcile(v: V_<Desc>): Promise<boolean> {
		const [k, row] = this._makeDehydrated(v);

		return this._db._tx(() => {
			if (!this._versioned()) {
				this._table.put(k, row);
				return true;
			}
			const u = this._table.get(k);
			if (u === undefined) {
				this._table.put(k, row);
				return true;
			}
			if (this._compare(u as E_<Desc>, v) >= 0) {
				return false;
			}
			this._table.put(k, row);
			return true;
		});
	}

	/**
	 * Read one row, apply fn to its hydrated value, and write the result back
	 * — one _tx, so a guard that throws inside fn refuses the write with
	 * nothing written and an answer that cannot go stale before the write
	 * lands. `by` is a primary key or a query object shaped like the ones the
	 * generated lookups build.
	 *
	 * A row that is not there is NotFound: updating is a promise about an
	 * existing row, and quietly inserting instead would be a different
	 * operation wearing its name.
	 */
	async _update(
		by: Key | Record<string, unknown>,
		fn: (v: V_<Desc>) => V_<Desc>,
	): Promise<V_<Desc>> {
		if (typeof by === "object") this._checkQuery(by as Record<string, unknown>);
		return this._db._tx(() => {
			const row =
				typeof by === "object"
					? this._table.find(by as Record<string, unknown>)
					: this._table.get(by);
			if (row === undefined) throw this._err("not found", Code.NotFound);
			const v = fn(this._hydrate(row));
			const [k, data] = this._makeDehydrated(v);
			this._table.put(k, data);
			return v;
		});
	}

	/**
	 * Remove one row, and say NotFound when there was nothing to remove —
	 * erasing a row that does not exist is a caller holding a stale name, and
	 * telling them beats succeeding at nothing.
	 */
	async _delete(by: Key | Record<string, unknown>): Promise<void> {
		if (typeof by === "object") this._checkQuery(by as Record<string, unknown>);
		return this._db._tx(() => {
			const gone =
				typeof by === "object"
					? this._table.deleteBy(by as Record<string, unknown>)
					: this._table.delete(by);
			if (!gone) throw this._err("not found", Code.NotFound);
		});
	}
}
