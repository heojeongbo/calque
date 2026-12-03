// Package servicemerge joins generated protobuf services with hand-written
// RPCs and supporting messages. It preserves declaration text and uses the
// protobuf grammar to locate boundaries; it does not merge message fields.
package servicemerge

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/bufbuild/protocompile/ast"
	"github.com/bufbuild/protocompile/parser"
	"github.com/bufbuild/protocompile/reporter"
)

// Merge adds extension RPCs to services already declared in base, unions
// imports, and appends extension messages and enums. Base owns file options.
// Both inputs must have the same package and syntax/edition. Unknown services,
// duplicate declarations/RPCs and conflicting import modifiers are errors.
// Neither input is mutated. Imports need not be available on disk.
func Merge(base, extension []byte) ([]byte, error) {
	b, err := parse("base.proto", base)
	if err != nil {
		return nil, err
	}
	e, err := parse("extension.proto", extension)
	if err != nil {
		return nil, err
	}
	if b.pkg != e.pkg || b.syntax != e.syntax {
		return nil, fmt.Errorf("base and extension must use the same package and syntax/edition")
	}
	for path, qualifier := range e.imports {
		if original, ok := b.imports[path]; ok && original != qualifier {
			return nil, fmt.Errorf("conflicting import modifiers for %q", path)
		}
	}
	return merge(b, e)
}

type file struct {
	path, pkg, syntax string
	tail              string
	head, imp, opt    []string
	imports           map[string]string
	services, decls   []*block
}

type block struct {
	name               string
	lead, body         []string
	open, inner, close string
	methods            []string
}

func (b *block) lines() []string { return append(append([]string{}, b.lead...), b.body...) }

func parse(name string, src []byte) (*file, error) {
	if !utf8.Valid(src) {
		return nil, fmt.Errorf("%s: protobuf source is not valid UTF-8", name)
	}
	tree, err := parser.Parse(name, bytes.NewReader(src), reporter.NewHandler(nil))
	if err != nil {
		return nil, err
	}
	f := &file{path: name, imports: map[string]string{}}
	cursor := 0
	raw := func(n ast.Node) (int, int) {
		info := tree.NodeInfo(n)
		start := info.Start().Offset
		return start, start + len(info.RawText())
	}
	for _, n := range []ast.Node{tree.Syntax, tree.Edition} {
		// Typed nil nodes must not be passed to NodeInfo.
		switch v := n.(type) {
		case *ast.SyntaxNode:
			if v == nil {
				continue
			}
			f.syntax = "syntax:" + v.Syntax.AsString()
		case *ast.EditionNode:
			if v == nil {
				continue
			}
			f.syntax = "edition:" + v.Edition.AsString()
		}
		_, end := raw(n)
		if end < len(src) && src[end] == '\n' {
			end++
		}
		f.head = append(f.head, string(src[cursor:end]))
		cursor = end
	}
	seen := map[string]bool{}
	for _, node := range tree.Decls {
		start, end := raw(node)
		if end < len(src) && src[end] == '\n' {
			end++
		}
		prefix := string(src[cursor:start])
		text := string(src[start:end])
		cursor = end
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		var b *block
		switch n := node.(type) {
		case *ast.PackageNode:
			f.pkg = string(n.Name.AsIdentifier())
			f.head = append(f.head, prefix, text)
		case *ast.ImportNode:
			qualifier := ""
			if n.Public != nil {
				qualifier = "public "
			}
			if n.Weak != nil {
				qualifier = "weak "
			}
			path := n.Name.AsString()
			if q, ok := f.imports[path]; ok && q != qualifier {
				return nil, fmt.Errorf("%s: conflicting import modifiers for %q", name, path)
			}
			f.imports[path] = qualifier
			f.imp = append(f.imp, fmt.Sprintf("import %s%q;", qualifier, path))
			f.head = append(f.head, prefix)
		case *ast.OptionNode:
			f.head = append(f.head, prefix)
			f.opt = append(f.opt, text)
		case *ast.ServiceNode:
			b = &block{name: string(n.Name.Val), body: []string{text}}
			open, _ := raw(n.OpenBrace)
			close, _ := raw(n.CloseBrace)
			bodyStart := open + 1
			if bodyStart < len(src) && src[bodyStart] == '\n' {
				bodyStart++
			}
			closeStart := close
			for closeStart > bodyStart && (src[closeStart-1] == ' ' || src[closeStart-1] == '\t') {
				closeStart--
			}
			b.open = string(src[start:bodyStart])
			if !strings.HasSuffix(b.open, "\n") {
				b.open += "\n"
			}
			b.inner = string(src[bodyStart:closeStart])
			if b.inner != "" && !strings.HasSuffix(b.inner, "\n") {
				b.inner += "\n"
			}
			b.close = string(src[closeStart:end])
			if !strings.HasSuffix(b.close, "\n") {
				b.close += "\n"
			}
			methods := map[string]bool{}
			for _, decl := range n.Decls {
				if rpc, ok := decl.(*ast.RPCNode); ok {
					method := string(rpc.Name.Val)
					if methods[method] {
						return nil, fmt.Errorf("%s: service %s redeclares rpc %s", name, b.name, method)
					}
					methods[method] = true
					b.methods = append(b.methods, method)
				}
			}
			f.services = append(f.services, b)
		case *ast.MessageNode:
			b = &block{name: string(n.Name.Val), body: []string{text}}
			f.decls = append(f.decls, b)
		case *ast.EnumNode:
			b = &block{name: string(n.Name.Val), body: []string{text}}
			f.decls = append(f.decls, b)
		case *ast.EmptyDeclNode:
			f.head = append(f.head, prefix, text)
		default:
			return nil, fmt.Errorf("%s: unsupported top-level declaration %T", name, node)
		}
		if b != nil {
			if seen[b.name] {
				return nil, fmt.Errorf("%s redeclares %s", name, b.name)
			}
			seen[b.name] = true
			// Preserve detached comment banners as well as touching comments.
			lead := strings.TrimLeft(prefix, "\r\n")
			if strings.TrimSpace(lead) != "" {
				b.lead = []string{lead}
			}
		}
	}
	f.head = []string{strings.TrimRight(strings.Join(f.head, ""), "\r\n") + "\n"}
	f.tail = string(src[cursor:])
	return f, nil
}
