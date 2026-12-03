# Merge generated and hand-written services

`servicemerge.Merge(base, extension []byte) ([]byte, error)` joins a generated
service contract with hand-written RPCs. Protobuf cannot reopen a service in a
second file; this package produces one source file before code generation.

```go
import "github.com/heojeongbo/calque/servicemerge"

merged, err := servicemerge.Merge(generated, handwritten)
if err != nil {
    return err
}
```

The base owns file options. Both files must use the same package and syntax or
edition. Imports are deduplicated and sorted, including `public` and `weak`
modifiers. Extension RPCs join an existing service; extension messages and enums
are appended. Declaration text, indentation and detached comment banners are
preserved. Compact declarations and braces inside block comments are parsed with
`protocompile`, which is already a calque dependency.

The function rejects unknown services, duplicate declarations or RPCs, conflicting
import modifiers, invalid UTF-8 and malformed syntax. It does not combine fields
inside messages, resolve imports, or link types. Compile the result with your
normal protobuf toolchain to check type references and options. Top-level
`extend` declarations are outside this API's scope.

No filesystem, generator configuration, CLI package, or application-specific
annotations are involved. The caller reads inputs, handles errors and writes the
result. Tests include compact syntax, comments, import semantics, collisions,
and a fuzz regression for invalid UTF-8 input.
