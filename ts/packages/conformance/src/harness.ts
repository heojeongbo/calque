import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";

/**
 * What one store has to provide for the suite to run against it.
 *
 * The suite never names a store. It opens one, builds the generated tables
 * over it, and calls the methods the generator emitted — so a third backend
 * buys the same checks by implementing this and nothing else, which is the
 * sentence docs/conformance.md ends on.
 */
export interface AdapterUnderTest {
	/** name is the subtest's name: "dexie", "memory". */
	name: string;

	/**
	 * open builds a database from the generated `schemas()` map and returns
	 * whatever the generated tables' constructors take.
	 */
	open(schemas: Record<string, unknown>): unknown;
}

/** A generated table, seen through the operations the suite calls. */
export interface Table {
	add(req: unknown): Promise<unknown>;
	get(req: unknown): Promise<unknown>;
	patch(req: unknown): Promise<unknown>;
	erase(req: unknown): Promise<unknown>;
	_reconcile(v: unknown): Promise<boolean>;
}

/** What one corpus package gives the suite to work with. */
export interface Fixture {
	/** schemas is the generated `schemas()` map, for the adapter to open. */
	schemas: Record<string, unknown>;
	/** tables builds one table per entity over an open database. */
	tables(db: unknown): Record<string, Table>;
	/** message schemas the suite constructs requests with. */
	desc: Record<string, never>;
}

const uuid = (n: number): Uint8Array => {
	const b = new Uint8Array(16);
	b[15] = n;
	// A v4 nibble, so the bytes are a plausible uuid rather than merely
	// sixteen of them.
	b[6] = 0x40;
	b[8] = 0x80;
	return b;
};

/** code is the ConnectError code of a rejection, or the error itself. */
async function codeOf(p: Promise<unknown>): Promise<Code | Error> {
	try {
		await p;
		throw new Error("expected a rejection");
	} catch (e) {
		if (e instanceof ConnectError) return e.code;
		return e as Error;
	}
}

/**
 * runErased runs conformance items 5, 6 and 7 against one adapter, over the
 * erasedtest corpus: a versioned entity with a soft-delete stamp, a unique
 * edge as a lookup key, an immutable prop and a nullable one.
 *
 * Every check here is a sentence from docs/conformance.md, executed. They ran
 * as assertions for two generators before this: the predecessor's TypeScript
 * ORM had no tests at all, and calque's own goldens prove what is emitted
 * rather than what it does — which is how a read that corrupted the store and
 * a patch that overwrote fields nobody sent both passed every gate there was.
 */
export function runErased(
	adapter: AdapterUnderTest,
	f: {
		schemas: Record<string, unknown>;
		tables(db: unknown): { holder: Table; credential: Table };
		// The generated schemas are nominally typed per corpus, and the
		// harness is written once for all of them.
		// biome-ignore lint/suspicious/noExplicitAny: one harness, many corpora
		desc: any;
	},
): void {
	describe(`${adapter.name}: erasedtest`, () => {
		const open = () => f.tables(adapter.open(f.schemas));

		const holderId = uuid(1);
		const otherId = uuid(2);

		async function seed(t: { holder: Table; credential: Table }) {
			await t.holder.add(
				create(f.desc.HolderAddRequestSchema, { id: holderId, alias: "h1" }),
			);
			await t.holder.add(
				create(f.desc.HolderAddRequestSchema, { id: otherId, alias: "h2" }),
			);
			return t.credential.add(
				create(f.desc.CredentialAddRequestSchema, {
					id: uuid(10),
					holder: { key: { case: "id", value: holderId } },
					username: "alice",
					secret: "s3cret",
					note: "keep",
				}),
			);
		}

		// Item 7: a key round-trips byte-identically, and a malformed one is
		// rejected rather than stored.
		it("round-trips a key, and refuses a malformed one", async () => {
			const t = open();
			await seed(t);

			const got = (await t.credential.get(
				create(f.desc.CredentialGetRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
				}),
			)) as { id: Uint8Array };
			expect(Array.from(got.id)).toEqual(Array.from(uuid(10)));

			expect(
				await codeOf(
					t.credential.get(
						create(f.desc.CredentialGetRequestSchema, {
							ref: { key: { case: "id", value: new Uint8Array([1, 2, 3]) } },
						}),
					),
				),
			).toBe(Code.InvalidArgument);
		});

		// Item 6: an edge round-trips as a reference -- the row names the row
		// it points at, and naming it back finds the same one.
		it("finds a row by the edge it points at", async () => {
			const t = open();
			await seed(t);

			const got = (await t.credential.get(
				create(f.desc.CredentialGetRequestSchema, {
					ref: {
						key: {
							case: "holder",
							value: { key: { case: "id", value: holderId } },
						},
					},
				}),
			)) as { username: string };
			expect(got.username).toBe("alice");

			expect(
				await codeOf(
					t.credential.get(
						create(f.desc.CredentialGetRequestSchema, {
							ref: {
								key: {
									case: "holder",
									value: { key: { case: "id", value: otherId } },
								},
							},
						}),
					),
				),
			).toBe(Code.NotFound);
		});

		// A read must not change what is stored. It is not a numbered item
		// because nobody thought a read could -- and then one did, in the
		// reference store, where every read rewrote the row it returned.
		it("reads the same row twice and gets the same answer", async () => {
			const t = open();
			await seed(t);

			const req = create(f.desc.CredentialGetRequestSchema, {
				ref: { key: { case: "id", value: uuid(10) } },
			});
			const first = (await t.credential.get(req)) as { username: string };
			const second = (await t.credential.get(req)) as { username: string };
			expect(second.username).toBe(first.username);

			// And the row is still findable by every name it had.
			const byEdge = (await t.credential.get(
				create(f.desc.CredentialGetRequestSchema, {
					ref: {
						key: {
							case: "holder",
							value: { key: { case: "id", value: holderId } },
						},
					},
				}),
			)) as { username: string };
			expect(byEdge.username).toBe("alice");
		});

		// A patch writes what the caller sent and nothing else. The guard is
		// its own check below; this is the half that silently overwrote every
		// unset scalar with a zero.
		it("patches only what the request carried", async () => {
			const t = open();
			const made = (await seed(t)) as { dateUpdated: unknown };

			await t.credential.patch(
				create(f.desc.CredentialPatchRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
					username: "bob",
					dateUpdated: made.dateUpdated,
				}),
			);

			const got = (await t.credential.get(
				create(f.desc.CredentialGetRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
				}),
			)) as { username: string; note: string; secret: string };
			expect(got.username).toBe("bob");
			expect(got.note).toBe("keep");
			expect(got.secret).toBe("s3cret");
		});

		// A nullable prop can be cleared, which is not the same as being set
		// to zero -- the distinction proto's implicit presence cannot carry
		// and the `_null` companion exists for.
		it("clears a nullable prop rather than zeroing it", async () => {
			const t = open();
			const made = (await seed(t)) as { dateUpdated: unknown };

			await t.credential.patch(
				create(f.desc.CredentialPatchRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
					noteNull: true,
					dateUpdated: made.dateUpdated,
				}),
			);

			const got = (await t.credential.get(
				create(f.desc.CredentialGetRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
				}),
			)) as { note?: string };
			expect(got.note ?? "").toBe("");
		});

		// Item 5: a stale write is refused, and the caller is told.
		it("refuses a stale write and says so", async () => {
			const t = open();
			const made = (await seed(t)) as { dateUpdated: unknown };

			// A version nobody holds: the epoch.
			const stale = create(f.desc.CredentialPatchRequestSchema, {
				ref: { key: { case: "id", value: uuid(10) } },
				username: "nope",
				dateUpdated: { seconds: 0n, nanos: 0 },
			});
			expect(await codeOf(t.credential.patch(stale))).toBe(
				Code.FailedPrecondition,
			);

			// Nothing was written.
			const got = (await t.credential.get(
				create(f.desc.CredentialGetRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
				}),
			)) as { username: string };
			expect(got.username).toBe("alice");

			// And the caller who holds the version gets through.
			await t.credential.patch(
				create(f.desc.CredentialPatchRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
					username: "carol",
					dateUpdated: made.dateUpdated,
				}),
			);
			const after = (await t.credential.get(
				create(f.desc.CredentialGetRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
				}),
			)) as { username: string };
			expect(after.username).toBe("carol");
		});

		// The guard can be overridden by a caller that says so, which is what
		// `<field>_force` is for.
		it("lets force through the guard", async () => {
			const t = open();
			await seed(t);

			await t.credential.patch(
				create(f.desc.CredentialPatchRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
					username: "forced",
					dateUpdatedForce: true,
				}),
			);
			const got = (await t.credential.get(
				create(f.desc.CredentialGetRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
				}),
			)) as { username: string };
			expect(got.username).toBe("forced");
		});

		// An entity that erases softly is stamped, not removed. What a read
		// then answers is a separate question -- LiveOnly is carried in the
		// plan and no target consumes it yet -- so this checks the stamp and
		// says nothing it cannot.
		it("stamps rather than removes when the schema erases softly", async () => {
			const t = open();
			await seed(t);

			await t.credential.erase(
				create(f.desc.CredentialRefSchema, {
					key: { case: "id", value: uuid(10) },
				}),
			);

			const got = (await t.credential.get(
				create(f.desc.CredentialGetRequestSchema, {
					ref: { key: { case: "id", value: uuid(10) } },
				}),
			)) as { dateErased?: unknown };
			expect(got.dateErased).toBeDefined();
		});

		// A row that is not there is an answer, not a crash and not silence.
		it("says not found rather than answering nothing", async () => {
			const t = open();
			await seed(t);

			expect(
				await codeOf(
					t.credential.get(
						create(f.desc.CredentialGetRequestSchema, {
							ref: { key: { case: "username", value: "nobody" } },
						}),
					),
				),
			).toBe(Code.NotFound);
		});
	});
}

/**
 * runNaming is conformance item 4's dynamic half: the generated lookup has to
 * find the row the generated schema declared.
 *
 * It is the one check that measures a bug instead of forbidding it. Under
 * `compat: orm-ts` the index is declared with a prop's proto name while the
 * row carries its JSON name, so the lookup finds nothing -- and IndexedDB
 * says nothing about it, which is why the live instances went unnoticed for
 * five months. `expectFound` is what the caller knows about the mode it
 * generated.
 */
export function runNaming(
	adapter: AdapterUnderTest,
	f: {
		schemas: Record<string, unknown>;
		tables(db: unknown): { device: Table };
		// biome-ignore lint/suspicious/noExplicitAny: one harness, many corpora
		desc: any;
	},
	expectFound: boolean,
): void {
	describe(`${adapter.name}: namingtest (multi-word names)`, () => {
		it(
			expectFound
				? "finds a row by a multi-word candidate key"
				: "declares an index no row carries, so the lookup cannot work",
			async () => {
				const t = f.tables(adapter.open(f.schemas));
				await t.device.add(
					create(f.desc.DeviceAddRequestSchema, {
						id: uuid(1),
						tokenHash: "t0ken",
						deviceId: "d-1",
						alias: "a",
					}),
				);

				let found = false;
				let err: unknown;
				try {
					await t.device.get(
						create(f.desc.DeviceGetRequestSchema, {
							ref: { key: { case: "tokenHash", value: "t0ken" } },
						}),
					);
					found = true;
				} catch (e) {
					err = e;
				}

				expect(found).toBe(expectFound);
				if (!expectFound) {
					// The store raises rather than answering: the query names
					// `tokenHash`, which is what the row carries, and the
					// schema string declared the index as `token_hash`, which
					// nothing does. IndexedDB's own silence is one layer below
					// -- an unresolvable key path is simply not indexed -- and
					// either way the lookup cannot work. Measured here rather
					// than asserted anywhere, because measuring it is what the
					// two live instances needed and never got.
					expect(err).toBeDefined();
				}
			},
		);
	});
}
