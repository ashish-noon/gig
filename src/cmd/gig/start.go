package main

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/sahil87/gig/internal/chats"
	"github.com/sahil87/gig/internal/launch"
)

const launchJSONUsage = "print gig's own failures as a schema-1 JSON error envelope (the agent's output is never wrapped)"

func startCmd(complete completionFunc) *cobra.Command {
	var req lookupRequest
	cmd := &cobra.Command{
		Use:   "start [role] [-- args...]",
		Short: "Start the agent that plays a role here, replacing this process",
		Long: `Start the agent that plays a role here. The role defaults to session. gig looks
the role up exactly as "gig who" does, context hooks included (unless --preset
is given), then replaces itself with the CLI's interactive start command, in
the current directory, with the same PID, stdin, stdout and stderr. Everything
after -- is appended to the agent's arguments unchanged.

For a known role, gig <role> is shorthand for gig start <role>.

--resume <cli>:<id> and --fork <cli>:<id> select the CLI that wrote the chat,
as --cli would, and append its resume or fork arguments to the start command.
For CLIs whose native fork requires locating the session file ({path}) or a
two-step creation (chat.fork_create: running the CLI's own fork command or
cloning its native session store), gig validates the binary and env first,
materializes the fork, validates the new id, and execs the CLI.
Checks run in this order: the reference's shape (exit 2) before anything is
read; gig's configuration (exit 1 when $HOME is unusable); the CLI and id
guards once the definitions load (exit 2), before any chat store is touched;
whether the CLI can resume or fork (exit 1).

` + lookupRoleHelp + `

gig runs the CLI directly, not through a shell, and from your PATH. From a
non-interactive caller that needs your shell's rc exports, run gig under
"$SHELL -i -c". A CLI definition's env references (NAME: "$OTHER") are read
from your environment; one that is unset is an error that names it. gig prints
nothing to stdout before the agent starts, warnings go to stderr, and --json
only shapes gig's own failures, which happen before the agent starts.

Exit codes: the agent's own once it runs; 1 unknown preset or CLI, a binary not
on PATH, an unset env reference or no $HOME; 2 usage error.`,
		Example: `  gig start
  gig start worker --preset claude-codex-kimi
  gig start review -c codex -m gpt-5.6-sol -e xhigh
  gig start worker -- --resume
  gig start --resume claude:6f1c2a9e-0000-4000-8000-000000000001`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: complete,
		RunE: func(cmd *cobra.Command, args []string) error {
			role, _, extra, err := launchArgs(cmd, args, 1)
			if err != nil {
				return err
			}
			return startRole(cmd, &req, role, extra)
		},
	}
	req.addFlags(cmd, "launch", launchJSONUsage)
	req.addChatFlags(cmd)
	return cmd
}

// startRole is the launch path shared by start, shorthand and the menu.
func startRole(cmd *cobra.Command, req *lookupRequest, role string, extra []string) error {
	res, err := req.resolveFull(cmd, role)
	if err != nil {
		return err
	}
	// Run binary and env checks BEFORE materializing a fork so a missing binary
	// or unset $ENV reference never creates an orphaned forked session.
	l, err := launch.Prepare(res.outcome.Decision, launch.Start, extra, os.Environ())
	if err != nil {
		return err
	}
	if res.needsForkPrepare {
		forkArgs, err := chats.PrepareFork(res.chatDef, res.chatID, l.Env)
		if err != nil {
			return err
		}
		argv := make([]string, 0, len(res.baseStart)+len(forkArgs)+len(extra))
		argv = append(argv, res.baseStart...)
		argv = append(argv, forkArgs...)
		argv = append(argv, extra...)
		l.Argv = argv
	}
	// Record the use before Exec replaces gig with the agent. This is local
	// file work and one process start, held to at most 300 ms.
	startPing().wait()
	return l.Exec()
}
