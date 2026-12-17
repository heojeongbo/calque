package cmd

import (
	"context"
	"fmt"
	"os"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"

	ormproto "github.com/heojeongbo/calque/proto/orm"
)

// NewCmdProto exposes the public proto sources from this build of calque.
func NewCmdProto() *xli.Command {
	return &xli.Command{
		Name:    "proto",
		Brief:   "manage calque's public annotation sources",
		Handler: xli.RequireSubcommand(),
		Commands: xli.Commands{&xli.Command{
			Name:  "export",
			Brief: "copy bundled annotation sources into a new directory",
			Synop: "The output directory must not exist; its parent must exist.\n" +
				"Copies orm.proto, orm/*.proto, README.md and LICENSE from this binary.",
			Flags: flg.Flags{
				&flg.String{Name: "out", Alias: 'o', Required: true, Brief: "new directory for the proto import root"},
			},
			Handler: xli.OnRun(func(ctx context.Context, cmd *xli.Command, next xli.Next) error {
				out, _ := flg.Get[string](cmd, "out")
				// Mkdir, not MkdirAll: an existing tree is never a copy target.
				// This also refuses files and symlinks, including dangling ones.
				if err := os.Mkdir(out, 0o755); err != nil {
					return fmt.Errorf("create proto export directory: %w", err)
				}
				if err := os.CopyFS(out, ormproto.Files()); err != nil {
					// Keep partial output for inspection; never remove an arbitrary
					// caller-supplied path on an error. Export again to a fresh path.
					return fmt.Errorf("export proto sources to %q (partial output retained): %w", out, err)
				}
				cmd.Printf("exported proto sources to %s\n", out)
				return next(ctx)
			}),
		}},
	}
}
