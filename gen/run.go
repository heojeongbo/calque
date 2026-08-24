package gen

import (
	"fmt"
	"io"

	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/pluginpb"

	"github.com/heojeongbo/calque/schema"
)

// Run generates everything the config asks for.
//
// The order matters and is the point: [Resolve] settles every name and every
// option and rejects whatever is left unclaimed, then the schema is checked
// against each backend's capabilities, and only then is anything rendered. A
// user who misspelled an option finds out before a file exists, not from output
// that quietly used a default.
func Run(s *schema.Schema, cfg *Config, r *Registry, options ...RunOption) (*Output, error) {
	opts := runOpts{warn: io.Discard}
	for _, o := range options {
		o(&opts)
	}
	if opts.progress == nil {
		opts.progress = NewProgress(nil)
	}

	plan, err := Resolve(cfg, r)
	if err != nil {
		return nil, err
	}
	reportEnv(cfg, opts.warn)

	out := NewOutput()
	var diags schema.Diagnostics

	opts.progress.Start(len(s.Sources()), len(plan))

	for _, p := range plan {
		opts.progress.TargetStart()

		// A storeless target skips all of this. Capabilities are facts about a
		// store, codecs are a store's transforms, and neither is a question about
		// output that describes no store -- running them anyway would let a
		// shortfall in a backend this target does not use stop a file it does.
		if p.Backend != nil {
			// Facts first, then policy. Every shortfall is computed and reported
			// whatever happens to it; the backend only decides which ones stop the
			// run. An accepted one still goes to stderr on every build, because a
			// constraint the store cannot hold does not stop being worth saying
			// once someone has agreed to live with it.
			accepted, refused := CheckCapabilities(s, p.Backend).Partition(p.Backend)
			if len(refused) > 0 {
				return nil, fmt.Errorf("%s: %w", p.Config.Label(), refused.Err())
			}
			if len(accepted) > 0 {
				fmt.Fprintf(opts.warn, "calque: %s: %v\n", p.Config.Label(), accepted.Err())
			}

			if err := checkCodecs(s, p.Backend); err != nil {
				return nil, fmt.Errorf("%s: %w", p.Config.Label(), err)
			}
		}

		g := newGenerator(s, p.Backend, p.Config, &diags)
		g.req, g.files, g.warn = opts.req, opts.files, opts.warn
		g.progress, g.label = opts.progress, p.Config.Label()
		files, err := p.Target.Emit(g)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Config.Label(), err)
		}
		for _, f := range files {
			if err := out.Add(p.Config.Label(), g.Out(f.Name), f.Body); err != nil {
				return nil, err
			}
		}
		opts.progress.TargetDone(p.Config.Label(), backendName(p.Backend), len(files))
	}
	opts.progress.Finish()

	// A target's own diagnostics are about the schema, so they are reported
	// the same way ormcompat's are.
	if err := diags.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// backendName is a backend's name, or "" when a storeless target has none.
func backendName(b Backend) string {
	if b == nil {
		return ""
	}
	return b.Name()
}

// checkCodecs verifies that every transform the backend chooses is one it says
// its runtime implements.
//
// This catches a calque bug rather than a user's, and says so: a backend naming
// a codec its runtime does not have would otherwise surface as a missing export
// in someone else's build.
//
// It covers Entities, not Sources: an entity reachable only as an edge target
// is never emitted, but a target still asks how its key is stored, so a codec
// the backend cannot answer for it is the same bug.
func checkCodecs(s *schema.Schema, b Backend) error {
	caps := b.Capabilities()
	for _, e := range s.Entities() {
		for _, p := range e.Props() {
			codec, err := b.Codec(p)
			if err != nil {
				return fmt.Errorf("backend %q: %s.%s: %w", b.Name(), e.FullName(), p.Name(), err)
			}
			if !caps.Supports(codec) {
				return fmt.Errorf(
					"backend %q chose codec %q for %s.%s, which it does not list as implemented (this is a calque bug)",
					b.Name(), codec, e.FullName(), p.Name())
			}
		}
	}
	return nil
}

// RunOption tunes a run.
type RunOption func(*runOpts)

type runOpts struct {
	req      *pluginpb.CodeGeneratorRequest
	files    *protoregistry.Files
	warn     io.Writer
	progress *Progress
}

// WithDescriptors hands targets the descriptor facts the schema deliberately
// does not carry: services, Ref messages, Go identifiers.
//
// The schema stays the only source of names. This is for everything else.
func WithDescriptors(req *pluginpb.CodeGeneratorRequest, files *protoregistry.Files) RunOption {
	return func(o *runOpts) { o.req, o.files = req, files }
}

// WithWarnings is where a shortfall goes when a backend is not strict. buf
// shows a plugin's stderr, so this reaches the person running the build.
func WithWarnings(w io.Writer) RunOption {
	return func(o *runOpts) {
		if w != nil {
			o.warn = w
		}
	}
}

// WithProgress reports what the run is doing while it does it.
//
// It is separate from WithWarnings on purpose. Progress is a convenience and
// can be turned off; a warning is a fact about the result and cannot. Putting
// them behind one switch would mean `quiet` silently hid a constraint the
// backend could not hold.
func WithProgress(p *Progress) RunOption {
	return func(o *runOpts) { o.progress = p }
}

// reportEnv says what the environment did, on the writer `quiet` cannot reach.
//
// Both halves are worth a line for the same reason, which is that an
// environment variable leaves no trace in the tree. One that was read can move
// emitted bytes with nothing in the repository recording it, so if it is not in
// the build log then two machines produce two trees and nothing says why. One
// that was not read is a typo, and reporting it is the same commitment
// CheckUnclaimed makes about a section name.
//
// The second is a warning and not an error, unlike CheckUnclaimed. A section in
// the file has an owner; an environment variable is ambient and may belong to
// something else on the machine entirely, and refusing to generate over one
// would make calque unusable on a developer's shell.
func reportEnv(cfg *Config, w io.Writer) {
	for _, e := range cfg.EnvApplied() {
		fmt.Fprintf(w, "calque: %s set %s from the environment\n", e.Name, e.Section)
	}
	for _, name := range cfg.UnreadEnv() {
		fmt.Fprintf(w, "calque: nothing reads %s\n", name)
	}
}
