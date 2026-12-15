package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/chats"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/render"
)

const defaultExportLimit = 20

type exportRenderResult struct {
	ID       string  `json:"id"`
	Format   string  `json:"format"`
	Markdown string  `json:"markdown"`
	Out      *string `json:"out,omitempty"`
}

func chatExportCmd() *cobra.Command {
	var asJSON, noNative, redact bool
	var summarySrc, outPath string
	cmd := &cobra.Command{
		Use:   "export <cli>:<id>",
		Short: "Export a chat into a portable snapshot bundle",
		Long: `Export a chat into a private, immutable snapshot bundle under gig's state
home (<state>/gig/exports/<YYMMDD-xxxxxx>/). The bundle holds manifest.yaml,
canonical transcript.jsonl (with full tool inputs and outputs), native/ session
files (unless --no-native), and an optional summary.md (--summary).

Pass --redact to scrub common secrets before writing, and --out <file.tar.gz>
to also write a portable tarball for moving chats across machines.

Exit codes: 0 success, 1 chat not found or CLI cannot export, 2 usage error.`,
		Example: `  gig chat export claude:6f1c2a9e-0000-4000-8000-000000000001
  gig chat export claude:6f1c2a9e-0000-4000-8000-000000000001 --redact --out chat.tar.gz --json
  gig chat export ls
  gig chat export render 261215-k8m2p4`,
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeChatReferences),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			if flags.Changed("out") && outPath == "" {
				return envelope.Usage("--out requires a file path")
			}
			var summary []byte
			if flags.Changed("summary") {
				var err error
				summary, err = chats.ReadSummarySource(summarySrc, cmd.InOrStdin())
				if err != nil {
					return err
				}
			}
			def, id, warnings, err := resolveChatReference(cmd, args[0])
			if err != nil {
				return err
			}
			res, err := chats.ExportChat(chats.ExportOptions{
				Def:      def,
				ID:       id,
				Summary:  summary,
				NoNative: noNative,
				Redact:   redact,
				OutPath:  outPath,
			})
			if err != nil {
				return err
			}
			return emit(cmd, asJSON, res, warnings, render.ChatExport(res))
		},
	}
	cmd.Flags().StringVar(&summarySrc, "summary", "", "attach a summary Markdown file (or - for stdin)")
	cmd.Flags().BoolVar(&noNative, "no-native", false, "omit native/ raw session files from the bundle")
	cmd.Flags().BoolVar(&redact, "redact", false, "scrub common credential patterns from exported artifacts")
	cmd.Flags().StringVar(&outPath, "out", "", "also write a portable .tar.gz archive to this path")
	cmd.Flags().BoolVar(&asJSON, "json", false, jsonFlagUsage)
	cmd.AddCommand(chatExportLSCmd(), chatExportShowCmd(), chatExportRmCmd(), chatExportRenderCmd())
	return cmd
}

func chatExportLSCmd() *cobra.Command {
	var asJSON bool
	limit := defaultExportLimit
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List stored chat export snapshots",
		Long: `List stored chat export snapshots under gig's state home, newest first.

Exit codes: 0 success, 1 state directory unreadable, 2 usage error.`,
		Example: `  gig chat export ls
  gig chat export ls --limit 5 --json`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 1 {
				return envelope.Usage("--limit must be at least 1")
			}
			rows, err := chats.ListBundles(limit)
			if err != nil {
				return err
			}
			return emit(cmd, asJSON, rows, nil, render.ChatExportList(rows))
		},
	}
	cmd.Flags().IntVar(&limit, "limit", defaultExportLimit, "maximum rows to return (at least 1)")
	cmd.Flags().BoolVar(&asJSON, "json", false, jsonFlagUsage)
	return cmd
}

func chatExportShowCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show <id>",
		Short: "Show metadata and file paths for one chat export",
		Long: `Show manifest metadata and bundle file paths for one stored chat export
without printing conversation text.

Exit codes: 0 success, 1 snapshot not found, 2 invalid export id or arguments.`,
		Example: `  gig chat export show 261215-k8m2p4
  gig chat export show 261215-k8m2p4 --json`,
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeExportIDs),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := chats.ShowBundle(args[0])
			if err != nil {
				return err
			}
			return emit(cmd, asJSON, res, nil, render.ChatExportShow(res))
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, jsonFlagUsage)
	return cmd
}

func chatExportRmCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "rm <id>",
		Short: "Delete a stored chat export snapshot",
		Long: `Delete one stored chat export snapshot from gig's state home.

Exit codes: 0 success, 1 snapshot not found, 2 invalid export id or arguments.`,
		Example: `  gig chat export rm 261215-k8m2p4
  gig chat export rm 261215-k8m2p4 --json`,
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeExportIDs),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := chats.RemoveBundle(args[0])
			if err != nil {
				return err
			}
			return emit(cmd, asJSON, res, nil, fmt.Sprintf("removed %s (%s)\n", res.ID, res.Path))
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, jsonFlagUsage)
	return cmd
}

func chatExportRenderCmd() *cobra.Command {
	var asJSON bool
	var format = "md"
	var outPath string
	cmd := &cobra.Command{
		Use:   "render <id>",
		Short: "Render a stored chat export as Markdown",
		Long: `Render a stored chat export's canonical transcript (and optional summary) to
Markdown on stdout or to --out <file>.

Exit codes: 0 success, 1 snapshot not found, 2 invalid export id, format or flags.`,
		Example: `  gig chat export render 261215-k8m2p4
  gig chat export render 261215-k8m2p4 --out transcript.md`,
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: firstArgCompletion(completeExportIDs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if format != "md" {
				return envelope.Usage("unsupported --format %q (want md)", format)
			}
			if cmd.Flags().Changed("out") && outPath == "" {
				return envelope.Usage("--out requires a file path")
			}
			bundle, err := chats.LoadBundle(args[0])
			if err != nil {
				return err
			}
			md := chats.RenderMarkdown(bundle)
			var outPtr *string
			if outPath != "" {
				absOut, err := filepath.Abs(outPath)
				if err != nil {
					absOut = outPath
				}
				if err := writeRenderedFile(absOut, []byte(md)); err != nil {
					return err
				}
				outPtr = &absOut
			}
			if asJSON {
				return writeEnvelope(cmd, exportRenderResult{
					ID:       bundle.Manifest.ID,
					Format:   format,
					Markdown: md,
					Out:      outPtr,
				}, nil, nil)
			}
			if outPtr != nil {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), *outPtr)
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), md)
			return err
		},
	}
	cmd.Flags().StringVar(&format, "format", "md", "output format (md)")
	cmd.Flags().StringVar(&outPath, "out", "", "write rendered output to this file")
	cmd.Flags().BoolVar(&asJSON, "json", false, jsonFlagUsage)
	return cmd
}

func writeRenderedFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gig-render-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
