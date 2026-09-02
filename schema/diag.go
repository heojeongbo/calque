package schema

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// Pos is where in a .proto something was written.
//
// The zero value means unknown, which is honest rather than exceptional: the
// spans come from the request's SourceCodeInfo, and buf sends it for the files
// being generated and may not for a file that is only imported.
type Pos struct {
	// File is the path as the request names it: apptest.proto.
	File string
	// Line and Column are 1-based, the way an editor counts. Zero is unknown.
	Line, Column int
}

// Known reports whether there is a position to print.
func (p Pos) Known() bool { return p.File != "" && p.Line > 0 }

// String is `file:line:col`, the spelling protoc and buf use and every editor
// already knows how to jump to.
func (p Pos) String() string {
	if !p.Known() {
		return ""
	}
	return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Column)
}

// PosOf is where a descriptor was written, or the zero Pos when the request did
// not carry the spans.
func PosOf(d protoreflect.Descriptor) Pos {
	if d == nil {
		return Pos{}
	}
	file := d.ParentFile()
	if file == nil {
		return Pos{}
	}
	loc := file.SourceLocations().ByDescriptor(d)
	if loc.Path == nil {
		// No span for this descriptor. The file is still worth naming: which
		// .proto to open is most of the answer.
		return Pos{File: file.Path()}
	}
	// protoreflect counts from zero and an editor counts from one.
	return Pos{File: file.Path(), Line: loc.StartLine + 1, Column: loc.StartColumn + 1}
}

// Diagnostic is one problem with one thing, named by the path to it.
type Diagnostic struct {
	// Path names what is wrong:
	//
	//	apptest.User.alias
	//	apptest.User.{indexes}(slug).refs[1]
	Path string

	// Msg says what is wrong: lower case, no trailing punctuation, and about
	// the schema rather than about calque.
	Msg string

	// Hint, when set, says what to do about it, on its own line. It is for the
	// cases where knowing the rule is the hard part.
	Hint string

	// Pos is where it was written, when the request said. Path names the thing
	// and Pos names the text: a reader needs the first to understand the
	// message and the second to go fix it.
	Pos Pos
}

func (d Diagnostic) String() string {
	s := d.Path + ": " + d.Msg
	if d.Pos.Known() {
		s = d.Pos.String() + ": " + s
	}
	if d.Hint != "" {
		s += "\n\t" + d.Hint
	}
	return s
}

// Diagnostics is every problem found, in the order they were found.
//
// Collecting rather than returning the first is the point. A schema with six
// bad annotations should take one run to fix, not six -- and a generator that
// stops at the first is a generator people run six times.
//
// The zero value is ready to use.
type Diagnostics struct {
	// found is shared with every Diagnostics that At produced, so a problem
	// recorded deep in a walk lands in the set the caller holds.
	found *[]Diagnostic
	// prefix is what At has accumulated.
	prefix string
	// pos is what For was last given, stamped on everything recorded through
	// this one.
	pos Pos
}

func (d *Diagnostics) store() *[]Diagnostic {
	if d.found == nil {
		d.found = &[]Diagnostic{}
	}
	return d.found
}

// At returns a Diagnostics that prefixes every path it is given, so a walk into
// an entity does not carry the path by hand and cannot forget it.
//
// It writes through to the Diagnostics it came from.
func (d *Diagnostics) At(prefix string) *Diagnostics {
	return &Diagnostics{found: d.store(), prefix: d.join(prefix), pos: d.pos}
}

// For returns a Diagnostics that stamps every problem it records with where the
// descriptor was written, so a walk into a prop does not carry the position by
// hand and cannot forget it.
//
// It is At for the other half of an error. The two ends of this have been in
// place for a while and only the middle was missing: calquetest compiles with
// SourceInfoStandard because the spans "let a diagnostic name a line rather
// than a message", and every spec carries the descriptor it came from because
// it "is for diagnostics". Nothing joined them, so a user was told which prop
// was wrong and never which line to open.
//
// It writes through to the Diagnostics it came from, the way At does.
func (d *Diagnostics) For(desc protoreflect.Descriptor) *Diagnostics {
	return &Diagnostics{found: d.store(), prefix: d.prefix, pos: PosOf(desc)}
}

func (d *Diagnostics) join(path string) string {
	switch {
	case d.prefix == "":
		return path
	case path == "":
		return d.prefix
	default:
		return d.prefix + "." + path
	}
}

// Add records a problem.
func (d *Diagnostics) Add(path, msg string) {
	s := d.store()
	*s = append(*s, Diagnostic{Path: d.join(path), Msg: msg, Pos: d.pos})
}

// Addf records a problem with a formatted message.
func (d *Diagnostics) Addf(path, format string, a ...any) {
	d.Add(path, fmt.Sprintf(format, a...))
}

// Hintf records a problem and what to do about it.
func (d *Diagnostics) Hintf(path, msg, hint string) {
	s := d.store()
	*s = append(*s, Diagnostic{Path: d.join(path), Msg: msg, Hint: hint, Pos: d.pos})
}

// Len is how many problems were found.
func (d *Diagnostics) Len() int {
	if d.found == nil {
		return 0
	}
	return len(*d.found)
}

// List is every problem found.
func (d *Diagnostics) List() []Diagnostic {
	if d.found == nil {
		return nil
	}
	return *d.found
}

// Err returns d when it holds anything and nil otherwise, so a caller can end
// with `return s, diags.Err()`.
func (d *Diagnostics) Err() error {
	if d.Len() == 0 {
		return nil
	}
	return d
}

// Error renders one diagnostic per line.
//
// The whole set goes into CodeGeneratorResponse.error, which buf prints
// verbatim, so this is what a user actually reads.
func (d *Diagnostics) Error() string {
	list := d.List()
	parts := make([]string, len(list))
	for i, diag := range list {
		parts[i] = diag.String()
	}
	return strings.Join(parts, "\n")
}
