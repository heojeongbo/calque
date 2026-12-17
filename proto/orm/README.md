# The vocabulary a schema imports

This tree is calque's published superset of the upstream `orm` vocabulary
(`buf.build/orm/orm`): every message, field and number upstream has, exactly,
plus what calque added — today `RpcOptions.list = 20` and `RpcList`,
`MessageOptions.scope = 20` and `Scope`. A schema that only uses upstream's
words can keep importing upstream; a schema that says `list` or `scope`
imports this tree instead, and nothing else about it changes — extensions
resolve by number, and the numbers agree.

Two drift tests hold the promise. `ormopt`'s upstream comparison asserts this
shape is upstream plus exactly the additions it names, so an upstream release
growing into a number calque took fails a test loudly instead of making one
annotation mean two things. A second asserts this tree and calque's internal
vendored copy (`proto/calque/orm`, package `calque.orm`) agree number for
number, so the vocabulary a schema is written against and the one calque
decodes are the same vocabulary.

This tree is embedded in the calque binary. Export it with the same pinned
tool used for generation:

```sh
go tool github.com/heojeongbo/calque proto export --out .calque-proto
```

The destination must not exist; its parent must exist. The export contains
`orm.proto`, all `orm/*.proto`, this README and the MIT license. It needs no
checkout or network access once the tool has been installed. Go callers can
also read the bundle through `github.com/heojeongbo/calque/proto/orm`'s `Files()`.

Add the exported directory as a proto import root or a local Buf workspace
module in place of `buf.build/orm/orm`. Do not load both vocabularies: they
declare the same symbols. The `go_package` lines still name upstream's module;
a Go consumer remaps them with a Buf managed-mode override if needed. Generate
only your application module, so the dependency's annotations do not become
unwanted application output.

All calque targets share this vocabulary. Its only external proto import is
`google/protobuf/descriptor.proto`, supplied by Buf/protoc. Generated services
may also import standard types such as `google/protobuf/empty.proto`, and types
from the application's own schema. These and application-specific dependencies
are resolved by the consumer's compiler. Backend libraries (ent, Dexie, and so
on) remain normal Go/npm/Swift dependencies, not files in this bundle. See
`docs/dependencies.md` in the calque repository for the complete dependency map.
