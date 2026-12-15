# Supported agent CLIs

gig ships one definition file per agent CLI, embedded in the binary. Adding a
CLI is one YAML file; a user file in `~/.config/gig/clis/` can add or replace
one. Every fact below is reported by `gig clis show <name>` (authoritative),
and `gig clis --json --full` returns them all in one call. The chat columns
describe `gig chat`; the lifecycle columns describe `gig events`.

`Verified` is the CLI version the definition's facts were last checked
against. `gig doctor` runs each installed CLI's version command and warns when
it is newer. The `run` column says whether the CLI has a headless form.

| CLI | Binary | Process names | Headless run | Prompt | Efforts | Skills (user / project) | Chat locate | Chat live | Resume | Fork | Start prompt | Verified |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| `agy` | `agy` | `agy`, `antigravity` | yes | `flag:-p` | low, medium, high, xhigh | `~/.gemini/config/skills`, `~/.agents/skills` / `.agents/skills` | `agy` | — | `--conversation <id>` | — | `flag:--prompt-interactive` | 1.5.28 |
| `claude` | `claude` | `claude`, `claude-code` | yes | `stdin` | low, medium, high, xhigh, max | `${CLAUDE_CONFIG_DIR:-~/.claude}/skills` / `.claude/skills` | `claude` | `claude` | `--resume <id>` | `--resume <id> --fork-session` | `argument` | 2.1.332 |
| `codex` | `codex` | `codex` | yes | `stdin` | low, medium, high, xhigh | `${CODEX_HOME:-~/.codex}/skills`, `~/.agents/skills` / `.agents/skills` | `codex` | — | `resume <id>` | `fork <id>` | `argument` | 0.174.0 |
| `copilot` | `copilot` | `copilot` | yes | `flag:-p` | none, minimal, low, medium, high, xhigh, max | `${COPILOT_HOME:-~/.copilot}/skills`, `~/.agents/skills` / `.github/skills`, `.agents/skills`, `.claude/skills` | `copilot` | — | `--resume=<id>` | native clone → `--resume=<new-id>` | `flag:--interactive` | 1.0.121 |
| `gemini` | `gemini` | `gemini` (under `node`) | yes | `flag:-p` | — | `~/.gemini/skills`, `~/.agents/skills` / `.gemini/skills`, `.agents/skills` | `gemini` | — | `--resume <id>` | `--session-file <path>` | — | 0.65.0 |
| `kimi` | `kimi` | `kimi`, `kimi-code` | yes | `flag:-p` | — | `${KIMI_CODE_HOME:-~/.kimi-code}/skills`, `~/.agents/skills` / `.kimi-code/skills`, `.agents/skills` | `kimi` | — | `--session <id>` | `kimi fork <id>` → `--session <new-id>` | — | 2.9.0 |
| `opencode` | `opencode` | `opencode` | yes | `argument` | — | `${XDG_CONFIG_HOME:-~/.config}/opencode/skills`, `~/.claude/skills`, `~/.agents/skills` / `.opencode/skills`, `.claude/skills`, `.agents/skills` | `session export` | — | `--session <id>` | `opencode api POST /api/session/<id>/fork` → `--session <new-id>` | `flag:--prompt` | 2.4.4 |
| `pi` | `pi` | `pi` | yes | `stdin` | off, minimal, low, medium, high, xhigh, max | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/skills`, `~/.agents/skills` / `.pi/skills`, `.agents/skills` | `pi` | — | `--session <id>` | `--fork <id>` | `argument` | 1.9.0 |

`gemini` was not installed when these facts were checked: its row follows the
Gemini CLI's documentation and hexokit's last checked values (`0.65.0`), and is
marked unverified in its definition. See the [install guide](install.md) to add
gig to a machine.

## Lifecycle events

A **moment** is a point in an agent's turn a CLI can run a command at. gig's
vocabulary is `session_start`, `turn_start`, `tool_start`, `tool_end`, `waiting`
(the agent needs a person), `idle` (the turn ended) and `session_end`. Each
definition maps its CLI's own native events onto these moments under `events:`.
`gig events install --by <tool> -- <argv…>` writes a marked entry for every
moment of every installed CLI (or the `--cli` named ones), substituting
`{cli}`, `{moment}`, `{chat_field}`, `{mid_turn_sources}` and `{idle_field}`
into the argv at install time. The entry receives the CLI's payload on stdin
unchanged, discards its own output and always exits 0, so a hook can never
inject context, answer a permission or block a tool. `gig events rm --by <tool>`
removes only that tool's entries, `gig events status` reports current, stale and
dangling entries, and `gig doctor` adds an `events:<cli>` row per installed CLI
that holds marked entries. An events path may not contain a `..` component.

| CLI | Installer | Config | Moments (native events) | Chat field | Activation |
|---|---|---|---|---|---|
| `agy` | `named-json` | `~/.gemini/config/hooks.json` (key `gig-<tool>`) | session_start (`SessionStart`), turn_start (`PreInvocation`), tool_start (`PreToolUse`), tool_end (`PostToolUse`), idle (`Stop`, gated on `fullyIdle`); no waiting or session_end | `conversationId` | restart; prints nothing (a `PreToolUse` hook that prints `{}` denies the tool call) |
| `claude` | `nested-json` | `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json` | session_start (`SessionStart`), turn_start (`UserPromptSubmit`), tool_start (`PreToolUse`), tool_end (`PostToolUse`), waiting (`Notification`: permission_prompt\|elicitation_dialog\|agent_needs_input), idle (`Notification`: idle_prompt, `Stop`, `StopFailure`), session_end (`SessionEnd`) | `session_id` | restart |
| `codex` | `nested-json` | `${CODEX_HOME:-~/.codex}/hooks.json` | session_start, turn_start, tool_start, tool_end (`PostToolUse`), waiting (`PermissionRequest`), idle (`Interrupt`, `Stop`), session_end | `session_id` | trust under `/hooks`, then restart |
| `copilot` | `hook-file` | `${COPILOT_HOME:-~/.copilot}/hooks/gig-<tool>.json` | session_start (`sessionStart`), turn_start (`userPromptSubmitted`), tool_start (`preToolUse`), tool_end (`postToolUse`), waiting (`permissionRequest`, `notification`), idle (`notification` agent_idle, `agentStop`), session_end (`sessionEnd`) | `sessionId` | restart |
| `gemini` | `nested-json` | `~/.gemini/settings.json` | session_start, turn_start (`BeforeAgent`), tool_start (`BeforeTool`), tool_end (`AfterTool`), waiting (`Notification` ToolPermission), idle (`AfterAgent`), session_end — **unverified** | `session_id` | restart |
| `kimi` | `toml-block` | `${KIMI_CODE_HOME:-~/.kimi-code}/config.toml` | session_start, turn_start (`TurnStarted`), tool_start, tool_end, waiting, idle (`Interrupt`, `Stop`, `StopFailure`), session_end | `session_id` | start a new session |
| `opencode` | `opencode-plugin` | `${XDG_CONFIG_HOME:-~/.config}/opencode/plugins/gig-<tool>.js` | session_start (`session.created`), turn_start (`session.status` busy), waiting (`permission.asked`), idle (`session.idle`) | `session_id` | restart |
| `pi` | `pi-extension` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/extensions/gig-<tool>.js` | session_start, turn_start (`agent_start`), tool_start (`tool_execution_start`), tool_end (`tool_execution_end`), waiting (`ui_prompt_start`), idle (`agent_settled`), session_end (`session_shutdown`) | `session_id` | `/reload` or restart |
