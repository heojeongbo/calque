// Package ormcompat reads the orm.* annotations off a set of proto files and
// builds calque's schema from them.
//
// It is the only package that knows the annotation vocabulary exists.
// Everything downstream reads schema and nothing else, which is what keeps a
// change in the vocabulary from reaching a target, and a change in a target
// from needing to know how a schema was written down.
//
// It reads the *upstream* vocabulary. calque owns a copy of the option
// definitions under a different proto package, but extensions resolve by
// number, so a proto that imports "orm.proto" and writes (orm.field) is read
// here without alteration. See proto/calque/orm/orm.proto.
package ormcompat

import (
	"fmt"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/pluginpb"

	"github.com/heojeongbo/calque/ormopt"
	"github.com/heojeongbo/calque/schema"
)

// Parse builds the schema described by a plugin request.
//
// Every file in the request is read, not just the ones to generate: an entity
// reachable only as an edge target has to be understood for the edge to mean
// anything. Which files were asked for decides what is emitted, not what is
// modelled, and Schema.Sources is where that distinction lives.
func Parse(req *pluginpb.CodeGeneratorRequest) (*schema.Schema, error) {
	s, _, err := ParseFiles(req)
	return s, err
}

// ParseFiles is Parse, and also hands back the resolved file set.
//
// A target needs descriptors the schema deliberately does not carry: the
// TypeScript target reads each entity's service and its Ref message to emit a
// client, and the Go target needs protogen's idea of a Go identifier. Resolving
// the closure twice to get them would be wasteful and, worse, would leave two
// registries that could disagree.
//
// The schema stays the only source of *names*. This is for descriptor facts.
func ParseFiles(req *pluginpb.CodeGeneratorRequest) (*schema.Schema, *protoregistry.Files, error) {
	files, err := resolve(req.GetProtoFile())
	if err != nil {
		return nil, nil, err
	}
	s, err := parseWith(req, files)
	if err != nil {
		return nil, nil, err
	}
	return s, files, nil
}

// ParseProtogen builds the schema from a plugin protogen has already resolved.
//
// It exists for a plugin that is doing its own generation and wants calque's
// model of the schema rather than calque's output — the entities, their props,
// edges and indexes, with the annotations already read and validated.
//
// Taking a *protogen.Plugin does not make this package depend on protogen the
// way the package comment warns about. The caller has already built one, and
// therefore already paid protogen's price: every file in the closure needs a
// go_package. Parse is still the entry point for anything that has not.
func ParseProtogen(p *protogen.Plugin) (*schema.Schema, error) {
	// protogen builds Files by walking the request's proto_file in order, so
	// this is the same dependency-first order Parse sees and the entity order
	// does not depend on which entry point was used.
	in := make([]fileToParse, 0, len(p.Files))
	for _, f := range p.Files {
		in = append(in, fileToParse{fd: f.Desc, generate: f.Generate})
	}
	return parseDescriptors(in)
}

// fileToParse is one file and whether its entities are to be emitted.
//
// It is the whole of what parsing needs from a request. Narrowing to it is what
// lets a CodeGeneratorRequest and a protogen.Plugin share every line below.
type fileToParse struct {
	fd       protoreflect.FileDescriptor
	generate bool
}

func parseWith(req *pluginpb.CodeGeneratorRequest, files *protoregistry.Files) (*schema.Schema, error) {
	generate := make(map[string]bool, len(req.GetFileToGenerate()))
	for _, name := range req.GetFileToGenerate() {
		generate[name] = true
	}

	// In request order, which is dependency-first, so the schema's entity order
	// is stable and golden output does not move because a file was renamed.
	in := make([]fileToParse, 0, len(req.GetProtoFile()))
	for _, fdp := range req.GetProtoFile() {
		fd, err := files.FindFileByPath(fdp.GetName())
		if err != nil {
			return nil, fmt.Errorf("ormcompat: %s: %w", fdp.GetName(), err)
		}
		in = append(in, fileToParse{fd: fd, generate: generate[fd.Path()]})
	}
	return parseDescriptors(in)
}

func parseDescriptors(in []fileToParse) (*schema.Schema, error) {
	var diags schema.Diagnostics
	var entities []*schema.Entity

	for _, f := range in {
		if err := checkVocabulary(f.fd, &diags); err != nil {
			return nil, err
		}

		msgs := f.fd.Messages()
		for i := range msgs.Len() {
			md := msgs.Get(i)
			if !isEntity(md) {
				continue
			}
			if e := parseEntity(md, f.generate, &diags); e != nil {
				entities = append(entities, e)
			}
		}
	}

	// Report what the annotations got wrong before asking Build to make sense
	// of them: Build's diagnostics are about structure, and structure is hard
	// to talk about when the parts are wrong.
	if err := diags.Err(); err != nil {
		return nil, err
	}
	return schema.Build(entities)
}

// resolve turns the request's descriptors into a resolvable file set.
//
// It does not use protogen. protogen.Options.New fails on any file in the
// closure without a go_package, which is a Go import path -- and a proto tree
// generated only for TypeScript has no reason to carry one. protoc-gen-orm-ts
// avoided that by putting a Go import path in every TypeScript-only proto and
// then never using protogen's import handling for anything.
func resolve(fdps []*descriptorpb.FileDescriptorProto) (*protoregistry.Files, error) {
	set := &descriptorpb.FileDescriptorSet{File: fdps}
	files, err := protodesc.NewFiles(set)
	if err != nil {
		return nil, fmt.Errorf("ormcompat: build descriptors: %w", err)
	}
	return files, nil
}

// checkVocabulary refuses an annotation carrying a field calque does not know.
//
// Unknown bytes on an option message mean the user's buf.build/orm/orm declares
// something this copy of the vocabulary does not. Dropping them silently is how
// a schema comes to say one thing and generate another, so it is an error --
// and it says which option and where, because "upgrade calque" is only useful
// advice when it names what for.
func checkVocabulary(fd protoreflect.FileDescriptor, diags *schema.Diagnostics) error {
	at := diags.At(fd.Path())

	msgs := fd.Messages()
	for i := range msgs.Len() {
		md := msgs.Get(i)

		if unknown(proto.GetExtension(md.Options(), ormopt.E_Message)) {
			at.Hintf(string(md.Name()), "(orm.message) carries a field this calque does not know",
				"the schema was written against a newer buf.build/orm/orm; upgrade calque or remove the option")
		}

		fields := md.Fields()
		for j := range fields.Len() {
			f := fields.Get(j)
			where := string(md.Name()) + "." + string(f.Name())

			if unknown(proto.GetExtension(f.Options(), ormopt.E_Field)) {
				at.Hintf(where, "(orm.field) carries a field this calque does not know",
					"the schema was written against a newer buf.build/orm/orm; upgrade calque or remove the option")
			}
			if unknown(proto.GetExtension(f.Options(), ormopt.E_Edge)) {
				at.Hintf(where, "(orm.edge) carries a field this calque does not know",
					"the schema was written against a newer buf.build/orm/orm; upgrade calque or remove the option")
			}
		}
	}
	return nil
}

// unknown reports whether a decoded option kept bytes it could not name,
// anywhere in it.
//
// The walk is recursive on purpose. Unknown bytes land on the message that
// could not name them, and a vocabulary grows by nesting -- `list` is a field
// of RpcOptions, which is a field of MessageOptions -- so a check that read
// only the top level answered no for exactly the kind of addition the
// vocabulary actually gets. A schema saying `list: {...}` to a calque that
// predates the word must be an error naming the upgrade, not four silently
// dropped bytes and a List that never generates.
func unknown(v any) bool {
	m, ok := v.(proto.Message)
	if !ok || m == nil {
		return false
	}
	r := m.ProtoReflect()
	if !r.IsValid() {
		return false
	}
	return unknownDeep(r)
}

func unknownDeep(m protoreflect.Message) bool {
	if len(m.GetUnknown()) > 0 {
		return true
	}
	found := false
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsList() && fd.Kind() == protoreflect.MessageKind:
			l := v.List()
			for i := 0; i < l.Len(); i++ {
				if unknownDeep(l.Get(i).Message()) {
					found = true
					return false
				}
			}
		case fd.IsMap():
			if fd.MapValue().Kind() != protoreflect.MessageKind {
				return true
			}
			v.Map().Range(func(_ protoreflect.MapKey, mv protoreflect.Value) bool {
				if unknownDeep(mv.Message()) {
					found = true
					return false
				}
				return true
			})
			if found {
				return false
			}
		case fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind:
			if unknownDeep(v.Message()) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}
