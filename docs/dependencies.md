# Proto and runtime dependencies

Calque's public annotation vocabulary is common to all targets: Go/ent SQL,
TypeScript/Dexie, TypeScript/Memory, Swift/GRDB and the storeless service target.
A new backend using the same schema model does not need another `orm.proto`.

## Consume the versioned bundle

Pin the generator once in a Go module, then export its embedded sources:

```sh
go get -tool github.com/heojeongbo/calque@v0.9.0
go tool github.com/heojeongbo/calque proto export --out .calque-proto
```

The export includes every public `orm/*.proto`, including `order.proto` and
`patch_op.proto` used by service contracts, plus provenance and license. Its only
external import is `google/protobuf/descriptor.proto`. Buf/protoc provide the
standard protobuf definitions; calque does not ship a second copy. Generated
services may additionally use `google/protobuf/empty.proto` and application
message types such as timestamps.

For a local Buf workspace:

```yaml
# buf.yaml
version: v2
modules:
  - path: proto
  - path: .calque-proto
    name: buf.build/example/calque-orm
    lint:
      use: [MINIMAL]
      ignore: [.calque-proto]
```

That module name identifies a local workspace entry; it does not publish a BSR
module. Point `buf.gen.yaml`'s inputs at the owned `proto` module. Do not also
depend on `buf.build/orm/orm`: the two trees declare the same symbols. Generated
Go annotation descriptors, if needed, can use a managed `go_package` override
for this module instead of the upstream package named in the sources.

Keep the exported directory ignored and prepare it before lint/generation in
CI, or commit the exported files with their license and provenance. For ignored
output, export into a new temporary directory first; only replace the dedicated
cache after success. The CLI deliberately refuses an existing destination.

Go integrations can use `proto/orm.Files()` as an `fs.FS` without shelling out.
The bundle uses the same source files as the vocabulary drift tests; it includes
neither the private `calque.orm` decoder nor compiler-specific Go features.

## What the consumer still supplies

| Concern | Dependency owner |
|---|---|
| `orm.proto`, `orm/*.proto` | Calque module/tool version; bundled with every release |
| `google/protobuf/*.proto` | Buf/protoc standard imports; use a compiler supporting the schema's protobuf edition |
| OpenTelemetry, Google API, validation or other application imports | The application pins its required Buf modules/includes; these are not required by Calque's annotation bundle |
| Go/ent SQL | Application pins ent, protobuf, gRPC and UUID modules, protobuf/gRPC generators and ent codegen; see [Go runtime](targets/go.md#runtime) |
| TypeScript/Dexie | `@heojeongbo/calque-dexie`, its shared runtime, and peers `dexie`, `@bufbuild/protobuf`, `@connectrpc/connect` |
| TypeScript/Memory | `@heojeongbo/calque-memory`, its shared runtime, and peers `@bufbuild/protobuf`, `@connectrpc/connect` |
| Swift/GRDB | The target remains incomplete: emitted records refer to `CalqueGRDB`, which is not shipped here; the proto bundle does not supply that runtime |

There is no Calque Go runtime. The npm runtimes have their own versions; this
bundle release does not update or publish them. Backend database drivers remain
application dependencies as well.

## Adding another shared dependency

Add proto sources to Calque when Calque owns their contract or its generated
output requires them across consumers. Preserve import paths and extension
numbers, include the license/provenance, and add compilation/drift tests for the
whole import closure. Release them with the generator so callers have one pin.

Application-specific third-party protos stay in the consumer's dependency lock.
Copying all optional schemas into Calque would create competing versions without
making them required. Backend runtime packages likewise stay in their native
package managers; adding an ORM backend alone is not a reason to bundle them.
