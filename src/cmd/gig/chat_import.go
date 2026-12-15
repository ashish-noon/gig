package main

import (
	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/chats"
	"github.com/sahil87/gig/internal/envelope"
	"github.com/sahil87/gig/internal/render"
	"github.com/sahil87/gig/internal/roles"
)

func chatImportCmd() *cobra.Command {
	var asJSON bool
	var cliName, cwd string
	mode := chats.ImportModeAuto
	cmd := &cobra.Command{
		Use:   "import <id-or-path> --cli <target>",
		Short: "Import an exported chat snapshot for an agent CLI",
		Long: `Import a chat export snapshot (by export ID, bundle directory, or .tar.gz
archive) for a target agent CLI.

With --mode auto (the default):
- Same-CLI imports with native/ files use native mode (lossless session copy
  with fresh session ID and remapped --cwd).
- Cross-CLI imports into claude, codex, pi or copilot use canonical mode
  (synthesizing a target-native session with full tool inputs and outputs).
- CLIs without a native writer (or --mode prompt) materialize transcript.md
  and return a prompt pointing to it without touching the CLI's store.

Exit codes: 0 success, 1 snapshot/archive invalid, collision or unsupported mode,
2 usage error (missing --cli, unknown CLI or invalid --mode).`,
		Example: `  gig chat import 261215-k8m2p4 --cli codex
  gig chat import handoff.tar.gz --cli claude --cwd /repo --json
  gig chat import 261215-k8m2p4 --cli kimi`,
		Args:              usageArgs(cobra.ExactArgs(1)),
		ValidArgsFunction: completeImportSources,
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			if !flags.Changed("cli") || cliName == "" {
				return envelope.Usage("--cli is required")
			}
			if flags.Changed("cwd") && cwd == "" {
				return envelope.Usage("--cwd requires a directory")
			}
			if !roles.ValidName(cliName) {
				return envelope.Usage("invalid CLI name %q", cliName)
			}
			switch mode {
			case chats.ImportModeAuto, chats.ImportModeNative, chats.ImportModeCanonical, chats.ImportModePrompt:
			default:
				return envelope.Usage("invalid --mode %q (want auto, native, canonical, or prompt)", mode)
			}
			defs, err := loadDefinitions()
			if err != nil {
				return err
			}
			def, err := lookupCLI(defs, cliName)
			if err != nil {
				return err
			}
			res, err := chats.ImportChat(chats.ImportOptions{
				Source:    args[0],
				TargetDef: def,
				Cwd:       cwd,
				Mode:      mode,
			})
			if err != nil {
				return err
			}
			return emit(cmd, asJSON, res, defs.Warnings, render.ChatImport(res))
		},
	}
	cmd.Flags().StringVar(&cliName, "cli", "", "target agent CLI name (required)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "working directory for the imported session (default: current directory)")
	cmd.Flags().StringVar(&mode, "mode", chats.ImportModeAuto, "import mode: auto, native, canonical, or prompt")
	cmd.Flags().BoolVar(&asJSON, "json", false, jsonFlagUsage)
	if err := cmd.RegisterFlagCompletionFunc("cli", completeCLIs); err != nil {
		panic(err)
	}
	if err := cmd.RegisterFlagCompletionFunc("mode", completeImportModes); err != nil {
		panic(err)
	}
	return cmd
}
