package servicemerge

import (
	"fmt"
	"sort"
	"strings"
)

// merge folds ext into base.
//
// The shape of the result is fixed by what reads it: protoc, and a person diffing
// a regeneration. So every declaration comes out spelled exactly as it went in,
// and this decides only what order they are in and where the blank lines go.
func merge(base, ext *file) ([]byte, error) {
	if err := check(base, ext); err != nil {
		return nil, err
	}

	var out []string
	add := func(lines ...string) { out = append(out, lines...) }
	blank := func() { add("\n") }

	add(base.head...)

	// Imports: the union, sorted, which is what the whole file needs regardless
	// of which half asked for it. ext's edition, package and options are dropped
	// -- base is the authority on all three, and two `option go_package` lines
	// would not compile.
	if imports := union(base.imp, ext.imp); len(imports) > 0 {
		blank()
		for _, p := range imports {
			add(p + "\n")
		}
	}
	if len(base.opt) > 0 {
		blank()
		add(base.opt...)
	}

	// One service per entity, so a hand-written rpc lands in the same service the
	// generated ones are in. That is the only reason this program exists: proto
	// cannot re-open a service across files.
	for _, svc := range base.services {
		blank()
		if e := serviceNamed(ext, svc.name); e != nil {
			add(svc.lead...)
			add(svc.open)
			add(svc.inner)
			blank()
			add(e.inner)
			add(svc.close)
			continue
		}
		add(svc.lines()...)
	}

	for _, b := range base.decls {
		blank()
		add(b.lines()...)
	}
	for _, b := range ext.decls {
		blank()
		add(b.lines()...)
	}
	add(base.tail, ext.tail)

	return []byte(strings.Join(out, "")), nil
}

// check refuses the two things this cannot do, rather than doing something.
func check(base, ext *file) error {
	declared := map[string]bool{}
	for _, s := range base.services {
		declared[s.name] = true
	}
	for _, b := range base.decls {
		declared[b.name] = true
	}
	for _, b := range ext.decls {
		if declared[b.name] {
			return fmt.Errorf("%s redeclares %s, which %s already declares", ext.path, b.name, base.path)
		}
		declared[b.name] = true
	}

	// A service in ext that base does not generate would be dropped silently, and
	// dropping hand-written rpcs is the failure worth being loudest about.
	for _, e := range ext.services {
		if serviceNamed(base, e.name) == nil {
			return fmt.Errorf("%s declares service %s, which %s does not", ext.path, e.name, base.path)
		}
	}
	for _, svc := range base.services {
		if e := serviceNamed(ext, svc.name); e != nil {
			seen := map[string]bool{}
			for _, name := range append(append([]string{}, svc.methods...), e.methods...) {
				if seen[name] {
					return fmt.Errorf("service %s redeclares rpc %s", svc.name, name)
				}
				seen[name] = true
			}
		}
	}
	return nil
}

func serviceNamed(f *file, name string) *block {
	for _, s := range f.services {
		if s.name == name {
			return s
		}
	}
	return nil
}

// union is the two import lists merged and sorted, which is the order protoc-gen
// output and every human convention agree on.
func union(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range append(append([]string{}, a...), b...) {
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
