---
type: memory
description: "Agent CLI definitions covering YAML format, the eight shipped CLIs, placeholders, empty-argument dropping and executable lookup, headless prompt delivery, env references, model discovery, process, skills with call-time path expansion, screen patterns, chat facts (id, locate, live, export, import, resume, fork, start_prompt), lifecycle events, verified versions, extends flattening, user overrides and fail-open validation."
---
# Agent CLI Definitions

**Domain**: resolution

## Overview

What gig knows about an agent CLI — how to start it, how it takes a model and an effort level, the process it runs as, where it loads skills from, what its screen shows, where its chats live and how to resume or fork one, how it reports lifecycle events, and the version those facts were checked against — is data (Constitution V). One YAML file describes one CLI. Eight definitions ship embedded in the binary (`src/internal/clis/shipped/*.yaml`, `go:embed`); users add or replace definitions in `~/.config/gig/clis/<name>.yaml`. Loading, validation and flattening live in `src/internal/clis`. The resolver that consumes definitions is in [roles-and-resolver](/resolution/roles-and-resolver.md); the chat readers selected by `chat` are in [chats](/resolution/chats.md); the commands that show them, including `gig skills dirs`, are in [commands](/cli/commands.md). How a definition's `discover` key is used to list models is in [model-discovery](/resolution/model-discovery.md); how `events` is installed and inspected is in [lifecycle-events](/resolution/lifecycle-events.md).

## Requirements

### Requirement: File format
A definition SHALL be a YAML file whose keys are `description`, `start`, `run`, `prompt`, `roles`, `can`, `skill_prefix`, `extends`, `env`, `discover`, `process`, `skills`, `screen`, `chat`, `start_prompt`, `events` and `verified`. Unknown top-level keys are a validation error (strict decode).

| Key | Meaning |
|-----|---------|
| `description` | One plain line for display in `gig clis` |
| `start` | Argument list that starts an interactive session. Required, non-empty after flattening |
| `run` | Argument list for a headless run. Optional |
| `prompt` | How a prompt is delivered: `stdin` (default), `argument`, or `flag:<name>` such as `flag:-p` |
| `roles` | Map of role name to `{model, effort}`, with both fields optional |
| `can` | `{run, effort, resume, fork, export, import, native}`: booleans and `effort` list of supported levels |
| `skill_prefix` | Character the CLI uses to invoke a skill, `$` for codex and `/` for the rest |
| `extends` | Name of one parent definition |
| `env` | Map of environment variable name to a `$OTHER` reference |
| `discover` | How the CLI's models are discovered: `{reader: claude\|codex\|kimi\|pi}` or `{argv: [...]}`; `{}` means none. Optional |
| `process` | The process the CLI runs as: `{binary, comm?, host?, version?}`. Optional |
| `skills` | Where the CLI loads skills from: `{dirs?, project?}`. Optional |
| `screen` | Screen patterns: `{composer?, layouts?, dialogs?, walls?, paste_chips?, image_chips?, popups?}`. Optional |
| `chat` | Chat facts: `{id, locate, live?, export?, import?, resume?, fork?, fork_create?}`. Optional |
| `start_prompt` | How a start command takes an opening prompt: `argument` or `flag:<name>`. Optional |
| `events` | Lifecycle-event facts: `{installer, path, moments, payload?, reply?, note?}`. Optional |
| `verified` | The CLI version these facts were last checked against. Optional |

The CLI name is the file stem and SHALL match `^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`; role names under `roles` and the `extends` target follow the same rule.

After flattening, a definition with no `orchestrator` entry supplies its `session` defaults. An explicit `orchestrator` entry supplies only the fields it sets. Empty fields that the resolver cannot fill from flags or the preset use the CLI's own defaults. See [roles-and-resolver](/resolution/roles-and-resolver.md).

#### Scenario: Bad prompt mode
- **GIVEN** a user file `clis/x.yaml` with `prompt: carrier-pigeon`
- **WHEN** definitions are loaded
- **THEN** `x` is skipped with a warning naming the file and the `prompt` problem

### Requirement: Placeholders
`start` and `run` MAY contain only `{model}`, `{effort}`, `{dir}` and `{role}`. Any other `{…}` token is a validation error naming the token. `{dir}` is the basename of the directory gig was called from; `{role}` is the resolved role name; `{model}` and `{effort}` are the resolved values. `{id}` is a known placeholder only inside `chat.locate.export`, `chat.resume`, `chat.fork`, and `chat.fork_create.argv`, where it is required (except `chat.fork` may use `{path}` instead of `{id}`) and no `{model}`/`{effort}`/`{dir}`/`{role}` placeholder is allowed. `chat.fork_create.argv` also permits a standalone `"{}"` literal JSON object argument.

### Requirement: Empty-placeholder drop
After substitution, an argument containing a placeholder whose value is empty SHALL be dropped. When the argument immediately before it starts with `-` and contains no placeholder of its own, that flag is dropped too.

#### Scenario: Codex without effort
- **GIVEN** codex resolved with an empty effort
- **WHEN** `start` and `run` are substituted
- **THEN** both `-c` and `model_reasoning_effort={effort}` are absent

#### Scenario: Kimi without a model
- **GIVEN** kimi, which ships no model
- **WHEN** `gig who --cli kimi` runs
- **THEN** `start` is `["kimi","--auto"]` and `run` is `["kimi"]`

### Requirement: Installed executable
A definition is installed when the launch lookup finds the first surviving argument of its substituted, flattened `start`. `gig clis` and the unused-CLI check in doctor use the definition's `session` model and effort, the role `session` and the working directory basename where needed. For a CLI used by the roster, doctor checks the executable in each role's resolved `start`. See [commands](/cli/commands.md#requirement-gig-clis).

### Requirement: `discover`
`discover` is an optional map with exactly one of:

- `reader`: one of the built-in readers `agy`, `claude`, `codex`, `kimi`, `pi`;
- `argv`: a command, a non-empty list whose first element is not empty, run directly with no shell and printing a JSON array of models ([model-discovery](/resolution/model-discovery.md)).

`discover: {}` is valid and means no discovery. Validation refuses, naming the problem:

| Case | Message |
|------|---------|
| both `reader` and `argv` | `discover must set reader or argv, not both` |
| unknown reader | `discover.reader "x" is not a known reader (known: agy, claude, codex, kimi, pi)` |
| empty `argv` or empty first element | `discover.argv must be a command: a non-empty list whose first element is not empty` |
| a `{…}` token in `argv` | `discover.argv: {x} is not allowed (discover.argv takes no placeholders)` |

An unknown key under `discover` is a validation error (strict decode). An invalid user file is skipped with a warning like any other.

`gig clis show` prints `discover` in human YAML and JSON when the flattened definition has one and omits it otherwise.

#### Scenario: Both keys
- **GIVEN** a user file `clis/x.yaml` with `discover: { reader: codex, argv: [a] }`
- **WHEN** `gig clis` runs
- **THEN** `x` is not listed and a warning names the file and `discover must set reader or argv, not both`

### Requirement: `process`
`process` is an optional map `{binary, comm, host, version}`. Validation refuses, naming the field:

| Field | Rule |
|-------|------|
| `binary` | Required and non-empty when `process` is set; no `/` |
| `comm[]` | Optional list of non-empty strings, each with no `/` and no whitespace; default `[binary]` |
| `host` | Optional non-empty string with no `/` and no whitespace: an interpreter the CLI runs under as a script, so a process whose `comm` equals `host` is this CLI only when the basename of its first argument equals `binary` |
| `version` | Optional command: a non-empty list whose first element is non-empty, with no `{…}` placeholders (the `discover.argv` rule) |

`version` defaults to `[binary, --version]`. An unknown key under `process` is a validation error (strict decode). `process` is replaced whole through `extends`. `gig clis show` prints it in human YAML and JSON when set.

### Requirement: `skills` and path expansion
`skills` is an optional map `{dirs, project}`.

- `dirs[]` entries SHALL match `~/…`, `/…`, or `${NAME:-<default>}` where `NAME` matches `[A-Za-z_][A-Za-z0-9_]*` and `<default>` starts with `~/` or `/` or is exactly `~`. No other `$` form is accepted, including a `$` after `~/` or inside the default.
- `project[]` entries SHALL be relative: no leading `/` or `~`, no `..` segment and no `$`.

Expansion happens at call time, never at load: `~` and `~/…` use `$HOME`, and `${NAME:-default}` uses `$NAME` when it is set, non-empty and absolute, otherwise `default`, which is itself `~`-expanded. A relative override counts as unset. `$HOME` that is unset, empty or relative is an error rather than a relative path (see [commands](/cli/commands.md#requirement-gig-skills-dirs-cli)). Expansion reads the *agent CLI's* own home variables (CLAUDE_CONFIG_DIR, CODEX_HOME, COPILOT_HOME, KIMI_CODE_HOME, XDG_CONFIG_HOME); that is a fact about the CLI, not a gig preference, so Constitution VI does not apply. `skills` is replaced whole through `extends`, and an unknown key under it is a validation error.

#### Scenario: Codex home override
- **GIVEN** `CODEX_HOME=/x` and codex's `dirs[0]` is `${CODEX_HOME:-~/.codex}/skills`
- **WHEN** the directory is expanded
- **THEN** the result is `/x/skills`; with `CODEX_HOME` empty or unset it is `$HOME/.codex/skills`

### Requirement: `screen`
`screen` is an optional map `{composer, layouts, dialogs, walls, paste_chips, image_chips, popups}`. Validation refuses, naming the field and, for indexed entries, the index:

- `composer[]`, `dialogs[]`, and `popups[]` entries are non-empty strings.
- Each `layouts[]` entry is `{frame, glyph?, indent?, wrap_margin?, top_marker?, bottom_marker?, status_top?, scroll_borders?, dim_border_keeps_text?, placeholder_rgb?}`:
  - `frame` is one of `divider`, `box`, `opencode`, `codex`, `side-border`, `glyph`.
  - `glyph`, when set, is a single rune (`utf8.RuneCountInString == 1`), and is required when `frame` is `codex`, `side-border`, or `glyph`.
  - `indent` and `wrap_margin` are `>= 0`.
  - `placeholder_rgb`, when set, has length 3 with each channel in `0..255`.
- Each `walls[]` entry is `{kind, text}`, both non-empty; `kind` matches the CLI-name grammar `^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`.
- Each `paste_chips[]` and `image_chips[]` entry compiles as a Go RE2 regexp.

The chip patterns are matched against the capture with all whitespace removed. `screen` is replaced whole through `extends`, and an unknown key under it is a validation error.

#### Scenario: Bad chip pattern or layout
- **GIVEN** a user file `clis/x.yaml` with `screen: { paste_chips: ["["] }` or `screen: { layouts: [{ frame: nope }] }`
- **WHEN** `gig clis` runs
- **THEN** `x` is skipped with a warning naming `screen.paste_chips[0]` or `screen.layouts[0].frame`

### Requirement: `chat` and `start_prompt`
`chat` is an optional map naming a CLI's chat facts:

| Key | Meaning |
|-----|---------|
| `id` | The CLI's chat-id grammar as an RE2 pattern. Required when any other `chat` key is set |
| `locate` | `{reader: <name>}` or `{export: <argv>}` — exactly one. Readers: `agy`, `claude`, `codex`, `copilot`, `gemini`, `kimi`, `pi` |
| `live` | `{reader: <name>}`; only `claude` |
| `export` | `{reader: <name>}`; known: `agy`, `claude`, `codex`, `copilot`, `kimi`, `opencode`, `pi` |
| `import` | `{reader: <name>}`; known: `claude`, `codex`, `copilot`, `pi` |
| `resume` | argv appended to the start command to resume a chat; must contain `{id}` |
| `fork` | argv appended to the start command to fork a chat; must contain `{id}` or `{path}` (requiring `chat.locate`) |
| `fork_create` | two-step native fork before launching with `chat.resume`: either `{reader: <import reader>}` (native store clone, requiring `chat.locate` + `chat.resume`) or `{argv: [...], id_pattern\|id_json}` (CLI fork command returning the new id, requiring `chat.resume`). Mutually exclusive with `chat.fork` |

`chat.id` is compiled as a full-string match: gig wraps the pattern in `^(?:…)$`, so an alternation anchored at one end cannot admit a partial id. `chat.locate` sets exactly one of a known reader or a non-empty `export` argv. `chat.resume`, `chat.locate.export`, and `chat.fork_create.argv` are commands containing `{id}` (`chat.fork_create.argv` also allows standalone `"{}"`); `chat.fork` contains `{id}` or `{path}`. An unknown reader name is a validation error naming the valid readers. An unknown key under `chat` is a validation error (strict decode). An empty `chat` (no keys at all) is dropped.

`start_prompt` is `argument` or `flag:<name>` (the `prompt` grammar without `stdin`); unset means the start command takes no opening prompt.

`can.resume`, `can.fork`, `can.export` and `can.import` are derived: true exactly when the flattened `chat.resume`, `chat.fork` or `chat.fork_create`, `chat.export` / `chat.import` is set. A file MAY still write those `can.*` booleans, but a value that disagrees with the derived one makes the definition invalid, skipped with a warning naming the key.

#### Scenario: Resume without an id grammar
- **GIVEN** a user file `clis/x.yaml` with `chat: { resume: ["--resume", "{id}"] }` and no `chat.id`
- **WHEN** definitions are loaded
- **THEN** `x` is skipped with a warning naming `chat.id`

#### Scenario: Stale capability flag
- **GIVEN** a definition with `chat.resume` set and `can: { resume: false }`
- **WHEN** it is loaded
- **THEN** it is skipped with a warning that `can.resume` disagrees with `chat`

### Requirement: `events`
`events` is an optional block of lifecycle-event facts. `installer` (`{reader: <name>}`) and `path` are required once any `events` key is set, and `moments` must name at least one moment:

| Key | Meaning |
|-----|---------|
| `installer` | `{reader: <name>}`, one of the built-in installers `nested-json`, `named-json`, `hook-file`, `toml-block`, `opencode-plugin`, `pi-extension` |
| `path` | The config file, or (for `hook-file`, `opencode-plugin` and `pi-extension`) the directory gig writes its own file into. Uses the call-time `~`, `~/…`, `/…`, `${NAME:-default}…` grammar |
| `moments` | Map from a moment to a non-empty list of `{event, matcher?}`; `matcher` is the native matcher written verbatim, or for the plugin a filter on `event.status.type` |
| `payload` | Optional hook-stdin facts: `chat_field`, `mid_turn_sources`, `idle_field` |
| `reply` | Optional literal the installed entry prints instead of exiting silently (no shipped definition sets one: a `PreToolUse` handler that prints `{}` denies the tool call in agy) |
| `note` | Optional one-line activation step the person owns (Codex `/hooks` trust, restart notes) |

The moment names are the closed vocabulary in [lifecycle-events](/resolution/lifecycle-events.md#requirement-moment-vocabulary). Validation refuses, naming the problem: an unknown installer reader, an unknown moment, an empty moment list, a missing `event`, an unknown payload key, a malformed `path`, a control character in `payload`, or an `events` block with no keys. An invalid `events` block skips only that definition with a warning (fail-open), like every other definition error. A user definition can override or add `events` and thereby change what `gig events` writes.

`gig clis show <name>` (human YAML and JSON) and `gig clis --json --full` print `events` when the flattened definition has it, with `moments` and `payload`; `gig clis --json` without `--full` does not carry it.

#### Scenario: Unknown moment
- **GIVEN** a user file `clis/x.yaml` whose `events.moments` names `thinking`
- **WHEN** definitions are loaded
- **THEN** `x` is skipped with a warning naming `thinking` and the known moments

#### Scenario: Inherited events path
- **GIVEN** a user file `clis/x.yaml` with `extends: claude` and no `events`
- **WHEN** `gig clis show x --json` runs
- **THEN** `result.events` is claude's block, and `gig events status` reports x and claude as sharing one config path

### Requirement: `verified`
`verified` is an optional string matching `^[0-9]+(\.[0-9]+)*$`; an invalid value is a validation error naming `verified`. It records the CLI version the definition's facts were last checked against. Through `extends` the child's non-empty value wins. `gig doctor` compares the installed version against it (see [commands](/cli/commands.md#requirement-gig-doctor)).

### Requirement: Headless form
When `run` is absent or empty after flattening, `can.run` SHALL be `false` whatever the file says, and `command.run` is omitted from JSON output. When `run` is present, `can.run` defaults to `true` and the file may set it `false`.

### Requirement: `env` references
Each `env` value SHALL match `^\$[A-Za-z_][A-Za-z0-9_]*$`. A literal value is a validation error that names the key and never echoes the value (Constitution VII). `gig who --json` and `gig clis show` report the references verbatim. `gig doctor` checks whether each reference is set and nonempty and prints variable names only. `gig start` and `gig run` expand the values into the agent's environment at launch.

### Requirement: Launch applies `prompt` and `env`
`gig start` and `gig run` SHALL apply a flattened definition as follows (command behavior is in [commands](/cli/commands.md)):

- **`env`**: the agent's environment is the caller's plus, for each `NAME: "$OTHER"`, `NAME=<value of OTHER in the caller's environment>`, overriding an existing `NAME`. gig adds no other variable. An `OTHER` that is unset or empty fails the launch (exit 1) with `CLI "<cli>" needs $<OTHER> (for <NAME>), which is not set`, reporting the first in sorted `NAME` order; a value is never printed (Constitution VII).
- **`prompt`** (`gig run` only). When a second positional is present, gig uses it as given, including an empty string or trailing newlines, and skips its own stdin. In `stdin` mode the agent receives the prompt bytes on stdin followed by EOF. Without a second positional, `stdin` mode connects gig's stdin directly to the agent. In `argument` and `flag:<name>` modes, the agent gets `/dev/null` on stdin in either case. With no second positional, those modes read all of gig's stdin and strip trailing newlines (`\n` and `\r\n`). `argument` appends the prompt after any extra arguments given after `--`. `flag:<name>` appends `<name>` followed by the prompt in the same position.
- **`run` absent**: `gig run` fails (exit 1) naming the CLI before stdin is read; `gig start` is unaffected.
- **Binary**: `argv[0]` is looked up on the caller's `PATH`; a miss names the CLI and the binary and points at `~/.config/gig/clis/<cli>.yaml`.

#### Scenario: Unset reference
- **GIVEN** `env: { AGENT_KEY: "$SOURCE_KEY" }` and `SOURCE_KEY` empty in the caller's environment
- **WHEN** `gig start --cli <that>` runs
- **THEN** exit 1 naming `SOURCE_KEY` and `AGENT_KEY`, and the agent never starts

### Requirement: `extends`
A definition MAY extend one parent, resolved by name against the merged shipped and user set. Flattening is child over parent per field:

- `roles` merge per role and per field; `env` merges by key; `can` merges per field.
- `description`, `prompt` and `skill_prefix` take the child's value when non-empty.
- Lists (`start`, `run`, `can.effort`) share one rule: absent inherits the parent's list, present replaces it, and an explicitly empty list replaces it with nothing. `run: []` therefore removes the headless form.
- `discover` is replaced whole: absent inherits the parent's, present replaces it entirely, and `discover: {}` replaces it with no discovery.
- `process`, `skills` and `screen` follow the same replace-whole rule as `discover`.
- `chat` merges per sub-key: `id`, `locate`, `live`, `export`, `import`, `resume` and `fork` each replace the parent's when set. `start_prompt` is a scalar: the child's non-empty value wins.
- `events` merges per sub-key: `installer`, `path`, `reply` and `note` are child-wins when present (including an explicitly empty `reply` or `note`); `moments` merge per moment (a child's list replaces the parent's for that moment); `payload` merges per field.
- `verified` takes the child's value when non-empty.
- `start` MUST be non-empty after flattening.

A chain longer than 5 definitions, a cycle, or an unknown parent is a validation error for the definitions involved.

#### Scenario: Inherit discovery
- **GIVEN** user `clis/codex2.yaml` with `extends: codex` and no `discover`
- **WHEN** `gig clis show codex2 --json` runs
- **THEN** `result.discover` is `{"reader": "codex"}`, and the same file with `discover: {}` shows no `discover`

#### Scenario: Inherit and add env
- **GIVEN** user `clis/claude-moonshot.yaml` with `extends: claude`, `env: { ANTHROPIC_API_KEY: "$MOONSHOT_API_KEY" }` and `roles: { worker: { model: kimi-k3 } }`
- **WHEN** `gig who worker --cli claude-moonshot --json` runs
- **THEN** `command.start` is claude's argument list with `kimi-k3`, `env` is `{"ANTHROPIC_API_KEY": "$MOONSHOT_API_KEY"}`, and `gig who session --cli claude-moonshot` still resolves claude's `opus`

### Requirement: Shipped definitions
gig SHALL ship `agy`, `claude`, `codex`, `copilot`, `gemini`, `kimi`, `opencode` and `pi`. Each carries `process`, `skills`, `events` and `verified`, `chat` where chats can be located, resumed or forked, `start_prompt` where an opening prompt is accepted, and `screen` where values are known. Their `description` values are `agy (Gemini)`, `Claude Code`, `OpenAI Codex CLI`, `GitHub Copilot CLI; uses its default model unless a preset names one`, `Gemini CLI; uses its default model unless a preset names one`, `Kimi CLI; uses your default_model unless a preset names a model` and `OpenCode; uses its default model unless a preset names one` and `pi coding agent; uses its default model unless a preset names one`, respectively. The YAML comments in each shipped file carry provenance.

| CLI | session | orchestrator | worker | review | fast | prompt | `can.effort` | `skill_prefix` |
|-----|---------|--------------|--------|--------|-------|--------|--------------|----------------|
| claude | opus / high | sonnet / medium | sonnet / high | opus / high | sonnet / medium | stdin | low…max | `/` |
| codex | gpt-6.3-astra / high | gpt-6.3-astra / medium | gpt-6.3-astra / high | gpt-5.6-sol / xhigh | gpt-5.6-luna / low | stdin | low…xhigh | `$` |
| agy | gemini-4-carbon / high | gemini-4-carbon / medium | gemini-4-carbon / high | gemini-4-carbon / high | gemini-3.8-flash / low | `flag:-p` | low…xhigh | `/` |
| kimi | none | no entry | none | none | none | `flag:-p` | none | `/` |
| gemini | none | no entry | none | none | none | `flag:-p` | none | `/` |
| copilot | none | no entry | none | none | none | `flag:-p` | none…max | `/` |
| opencode | none | no entry | none | none | none | `argument` | none | `/` |
| pi | none | no entry | none | none | none | `stdin` | off…max | `/skill:` |

- claude `start` is `claude --permission-mode bypassPermissions -n {dir} --model {model} --effort {effort}`; `run` swaps `-n {dir}` for `-p`. Native is `true`.
- codex `start` is `codex --dangerously-bypass-approvals-and-sandbox -m {model} -c model_reasoning_effort={effort}`; `run` inserts `exec` after `codex`.
- agy `start` is `agy --dangerously-skip-permissions --model {model} --effort {effort}`; `run` adds `--print-timeout 120m`. Model and effort are separate arguments: the model is a family id (`gemini-4-carbon`) and agy accepts exactly the levels the family lists as `<family>-<level>` ids. An empty effort drops `--effort` with its placeholder. `can.effort` is the union of the levels the listed models accept (see [model-discovery](/resolution/model-discovery.md#per-model-efforts-are-not-narrower-than-the-cli-union)).
- kimi `start` is `kimi --auto -m {model}` and `run` is `kimi -m {model}`. It ships no model for any role, so `-m` drops and kimi uses the user's own default model; its `run` carries no approval flag because `-p` rejects them.
- gemini `start` and `run` are `gemini --yolo -m {model}`.
- copilot `start` is `copilot --yolo --model {model} --reasoning-effort {effort}`; `run` adds `-s` after `--yolo`.
- opencode `start` is `opencode --auto -m {model}` and `run` is `opencode run --auto -m {model}`. Both take `-m` for the model, effort is the model's `#variant`, and the prompt for `run` is a positional argument. It ships no model for any role, so `-m` drops when no model is set and opencode uses its own default.
- pi `start` is `pi --model {model} --thinking {effort}` and `run` is `pi -p --model {model} --thinking {effort}`, with the prompt on stdin for `run` and a positional argument for `start`. `can.effort` is pi's seven thinking levels `off, minimal, low, medium, high, xhigh, max`. It ships no model and no effort for any role, so both placeholders drop with their flag and pi uses its own defaults (`settings.json` `defaultProvider`/`defaultModel`/`defaultThinkingLevel`) unless a preset names them. `skill_prefix` is `/skill:`, a multi-character string the field accepts as written.
- `can.resume`, `can.fork`, `can.export` and `can.import` follow each CLI's `chat.*` keys: all eight shipped CLIs can resume; `claude`, `codex`, `pi`, `gemini`, `kimi`, `opencode` and `copilot` can fork (`agy` has no native CLI fork); all seven non-gemini CLIs set `chat.export` (`can.export: true`); `claude`, `codex`, `pi` and `copilot` set `chat.import` (`can.import: true`); `gemini` sets neither export nor import. Except for claude, `native` is `false` for all eight.
- Discovery: agy, claude, codex, kimi and pi carry `discover: { reader: agy }`, `{ reader: claude }`, `{ reader: codex }`, `{ reader: kimi }` and `{ reader: pi }`; copilot, gemini and opencode have none.

**Chat facts**

| CLI | `chat.id` | `chat.locate` | `chat.live` | `chat.export` | `chat.import` | `chat.resume` | `chat.fork` | `start_prompt` |
|-----|-----------|---------------|-------------|---------------|---------------|---------------|-------------|----------------|
| claude | lowercase UUID | `claude` | `claude` | `claude` | `claude` | `--resume <id>` | `--resume <id> --fork-session` | `argument` |
| codex | UUID, any case | `codex` | — | `codex` | `codex` | `resume <id>` | `fork <id>` | `argument` |
| agy | UUID, any case | `agy` | — | `agy` | — | `--conversation <id>` | — | `flag:--prompt-interactive` |
| gemini | lowercase UUID | `gemini` | — | — | — | `--resume <id>` | `--session-file <path>` | — |
| kimi | `session_<lowercase UUID>` | `kimi` | — | `kimi` | — | `--session <id>` | `fork_create`: `kimi fork <id>` → `--session <new-id>` | — |
| opencode | `ses_<12 hex><14 alnum>` | `session export --sanitize` | — | `opencode` | — | `--session <id>` | `fork_create`: `opencode api POST /api/session/<id>/fork --data {}` → `--session <new-id>` | `flag:--prompt` |
| copilot | UUID, any case | `copilot` | — | `copilot` | `copilot` | `--resume=<id>` | `fork_create`: `{reader: copilot}` → `--resume=<new-id>` | `flag:--interactive` |
| pi | UUID, any case | `pi` | — | `pi` | `pi` | `--session <id>` | `--fork <id>` | `argument` |

The reader names in the table select a built-in reader ([chats](/resolution/chats.md)). opencode's locate is the export argv `opencode session export --sanitize -- {id}`. pi's `chat.id` is a case-insensitive UUID, so a custom `--session-id` token that is not a UUID is not a chat gig locates. The chat facts were checked against the verified versions below; gemini is unverified (not installed) and keeps hexokit's reader.

**Events facts**

Every shipped definition carries `events`. Each maps its native events onto the moments it reports; gemini is unverified.

| CLI | Installer | Path | Moments (native events) | Payload |
|-----|-----------|------|-------------------------|---------|
| claude | `nested-json` | `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json` | `session_start` SessionStart; `turn_start` UserPromptSubmit; `tool_start` PreToolUse; `tool_end` PostToolUse; `waiting` Notification(permission_prompt\|elicitation_dialog\|agent_needs_input); `idle` Notification(idle_prompt), Stop, StopFailure; `session_end` SessionEnd | `chat_field: session_id`, `mid_turn_sources: [compact]` |
| codex | `nested-json` | `${CODEX_HOME:-~/.codex}/hooks.json` | `session_start` SessionStart; `turn_start` UserPromptSubmit; `tool_start` PreToolUse; `tool_end` PostToolUse; `waiting` PermissionRequest; `idle` Interrupt, Stop; `session_end` SessionEnd | `chat_field: session_id`, `mid_turn_sources: [compact]` |
| gemini | `nested-json` | `~/.gemini/settings.json` | `session_start` SessionStart; `turn_start` BeforeAgent; `tool_start` BeforeTool; `tool_end` AfterTool; `waiting` Notification(ToolPermission); `idle` AfterAgent; `session_end` SessionEnd | `chat_field: session_id` |
| agy | `named-json` | `~/.gemini/config/hooks.json` | `session_start` SessionStart; `turn_start` PreInvocation; `tool_start` PreToolUse (matcher `*`); `tool_end` PostToolUse (matcher `*`); `idle` Stop | `chat_field: conversationId`, `idle_field: fullyIdle`; no `reply` |
| copilot | `hook-file` | `${COPILOT_HOME:-~/.copilot}/hooks` | `session_start` sessionStart; `turn_start` userPromptSubmitted; `tool_start` preToolUse; `tool_end` postToolUse; `waiting` permissionRequest, notification(permission_prompt\|elicitation_dialog); `idle` notification(agent_idle), agentStop; `session_end` sessionEnd | `chat_field: sessionId` |
| kimi | `toml-block` | `${KIMI_CODE_HOME:-~/.kimi-code}/config.toml` | `session_start` SessionStart; `turn_start` TurnStarted; `tool_start` PreToolUse; `tool_end` PostToolUse; `waiting` PermissionRequest; `idle` Interrupt, Stop, StopFailure; `session_end` SessionEnd | `chat_field: session_id` |
| opencode | `opencode-plugin` | `${XDG_CONFIG_HOME:-~/.config}/opencode/plugins` | `session_start` session.created; `turn_start` session.status(busy); `waiting` permission.asked; `idle` session.idle | `chat_field: session_id` |
| pi | `pi-extension` | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/extensions` | `session_start` session_start; `turn_start` agent_start; `tool_start` tool_execution_start; `tool_end` tool_execution_end; `waiting` ui_prompt_start; `idle` agent_settled; `session_end` session_shutdown | `chat_field: session_id` |

Each definition carries a one-line `note` naming the activation step the person still owns (restart the session, or trust Codex's hooks with `/hooks`). The installers, marks and write rules are in [lifecycle-events](/resolution/lifecycle-events.md).

**Process facts**

| CLI | `binary` | `comm` | `host` |
|-----|----------|--------|--------|
| claude | claude | `[claude, claude-code]` | — |
| codex | codex | `[codex]` | — |
| agy | agy | `[agy, antigravity]` | — |
| kimi | kimi | `[kimi, kimi-code]` | — |
| gemini | gemini | default `[gemini]` | node |
| copilot | copilot | `[copilot]` | — |
| opencode | opencode | `[opencode]` | — |
| pi | pi | `[pi]` | — |

Every definition leaves `process.version` at its default `[binary, --version]`.

**Skills facts**

| CLI | `dirs` (user) | `project` |
|-----|---------------|-----------|
| claude | `${CLAUDE_CONFIG_DIR:-~/.claude}/skills` | `.claude/skills` |
| codex | `${CODEX_HOME:-~/.codex}/skills`, `~/.agents/skills` | `.agents/skills` |
| agy | `~/.gemini/config/skills`, `~/.agents/skills` | `.agents/skills` |
| kimi | `${KIMI_CODE_HOME:-~/.kimi-code}/skills`, `~/.agents/skills` | `.kimi-code/skills`, `.agents/skills` |
| gemini | `~/.gemini/skills`, `~/.agents/skills` | `.gemini/skills`, `.agents/skills` |
| copilot | `${COPILOT_HOME:-~/.copilot}/skills`, `~/.agents/skills` | `.github/skills`, `.agents/skills`, `.claude/skills` |
| opencode | `${XDG_CONFIG_HOME:-~/.config}/opencode/skills`, `~/.claude/skills`, `~/.agents/skills` | `.opencode/skills`, `.claude/skills`, `.agents/skills` |
| pi | `${PI_CODING_AGENT_DIR:-~/.pi/agent}/skills`, `~/.agents/skills` | `.pi/skills`, `.agents/skills` |

Claude Code reads only its own directory, not `.agents/skills`. The opencode names were confirmed against its watcher logs; pi's come from its `skills.md` and `configuration.md`.

**Screen facts**

The composer glyph and layout are observed per CLI: agy `>`, claude `❯`, copilot `❯`, codex `›`, gemini `>`, kimi `>`. agy's is a bare `>` between two horizontal rules, observed in tmux on 1.5.28 signed in. opencode and pi draw bare bordered inputs with no prompt glyph, so they leave `composer` unset and describe their input geometry in `layouts`. agy's first-run trust and terms screens are onboarding screens, not walls over a drawn composer, so agy sets no wall. claude carries a `{kind: login, text: "Not logged in · Run /login"}` wall.

| CLI | `layouts` | `dialogs` | `paste_chips` | Other |
|-----|-----------|-----------|---------------|-------|
| claude | `divider` (`❯`, indent 2, margin 2), `glyph` (`❯`) | `Trust this project?` | `\[Pastedtext#\d+(?:\+\d+lines?\|\d+chars?)?\]` | image chip `\[Image#\d+\]` |
| codex | `divider` (`›`, indent 2, margin 3), `codex` (`›`, indent 2, margin 2) | `Confirm folder trust` | `\[PastedContent\d+chars?\](?:#\d+)?` | popup `Press enter to insert` |
| gemini | `divider` (`>`, indent 2, margin 2), `side-border` (`>`) | `Welcome back! You are currently not signed in.`, `Trust this project?` | `\[PastedText:\d+(?:chars?\|lines?)(?:#\d+)?\]` | — |
| kimi | `box` (`>`, indent 3, margin 5, `dim_border_keeps_text`) | — | `\[paste#\d+chars?\]` | — |
| opencode | `opencode` (indent 2, margin 5, `placeholder_rgb: [128,128,128]`) | — | `\[Pasted~\d+lines?\]` | — |
| pi | `divider` (margin 1, `status_top`, `scroll_borders`) | — | `\[paste#\d+(?:\+\d+lines?\|chars?)\]` | — |
| agy | `divider` (`>`, indent 2, margin 2), `side-border` (`>`) | `Trust this project?` | `\[Pastedtext#\d+(?:\+\d+lines?\|\d+chars?)?\]` | — |
| copilot | `divider` (`❯`, indent 2, margin 6, `Run on: ` / ` · @ files/ses`), `glyph` (`❯`) | `Copilot needs information.`, `Confirm folder trust` | none | — |

**Verified versions**

| CLI | `verified` |
|-----|-----------|
| claude | `2.1.332` |
| codex | `0.174.0` |
| copilot | `1.0.121` |
| kimi | `2.9.0` |
| opencode | `2.4.4` |
| pi | `1.9.0` |
| agy | `1.5.28` |
| gemini | `0.65.0` (unverified — not installed) |

The launch flags cite the `clis.<name>` keys in fab 2.31.1 `defaults.yaml` and were re-checked against the versions above. gemini's facts come from hexokit `f39ba09d` and Gemini CLI's documented flags and are marked unverified. Where a flag had changed, the shipped launch behavior was kept and the check reported rather than silently altered.

A shipped definition that fails to parse or validate is a build defect and fails the load.

### Requirement: User overrides and additions
A valid user file `~/.config/gig/clis/<name>.yaml` SHALL replace the shipped definition of the same name wholesale (no implicit merge), or add a CLI when the name is new. A definition's source is `user` (with its file path) or `shipped`. Only `*.yaml` files directly under `clis/` are read; a missing directory is empty.

#### Scenario: Override codex
- **GIVEN** a user `clis/codex.yaml` with a different `start`
- **WHEN** `gig who --cli codex --json` runs
- **THEN** `command.start` uses the user argument list and `gig clis --json` lists codex with `source: "user"` and its `path`

### Requirement: Fail-open on invalid user files
An invalid user file SHALL be skipped with the warning `skipping <path>: <reason>` on stderr and in `warnings`, and loading continues (Constitution III). A shipped definition of the same name stays in effect. A user file that parses and validates alone but fails at flatten time (cycle, chain too long, unknown parent, empty `start` after inheritance) is skipped as a whole in the same way: the shipped definition of that name replaces it, or the name is removed when there is none. Definitions are then flattened again until no entry changes, so a dependent resolves against the definitions actually in effect and is not blamed for its parent's failure; only the entry at fault, or one on a cycle, is skipped.

A CLI whose only definition is invalid is unknown: resolving it exits 1 with `unknown CLI "<name>" (known: …); its definition <path> is invalid and was skipped`.

#### Scenario: Self-extending shadow
- **GIVEN** user `clis/claude.yaml` containing only `extends: claude` and a valid `clis/claude-moonshot.yaml` extending `claude`
- **WHEN** `gig clis` runs
- **THEN** only `claude.yaml` is warned about, shipped `claude` keeps `source: shipped`, and `claude-moonshot` resolves against shipped `claude`

## Design Decisions

### Installation status uses the launch lookup
**Decision**: `gig clis` and doctor use `launch.Find` on the first surviving argument after launch substitution. The CLI list stores the boolean on `clis.Summary` and uses definition-only session inputs. Doctor checks resolved starts for used CLIs and uses the same definition inputs for unused CLIs.
**Why**: A single executable lookup gives listing, diagnostics and launch the same search and error rules. Keeping the lookup in `launch` preserves the dependency from `launch` to `clis`.
**Rejected**: A separate `exec.LookPath` in the list or doctor could diverge from launch. Checking the first written argument would miss the executable exposed by placeholder drops.
*Introduced by*: 261203-nmel-doctor-clis-installed-plain-descriptions

### Invalid user definitions fail open
**Decision**: A malformed `clis/*.yaml` is skipped with a warning and resolution continues with the remaining definitions.
**Why**: Constitution III — a broken optional source must never stop an agent from starting.
**Rejected**: Failing every command on any bad file — one stray file would break `gig who` for every role and CLI.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### Flatten-time failures fall back to shipped and dependents re-flatten
**Decision**: When a user entry fails at flatten time, the shipped definition of that name (or nothing) takes its place and the whole set is flattened again until stable; a failing entry whose parent also fails waits for the parent to settle.
**Why**: Without the fallback an invalid shadow of `claude` would poison every definition extending `claude`, although shipped `claude` is still in effect and valid.
**Rejected**: Skipping each failing entry independently in one pass — dependents would be reported as invalid for a fault that is not theirs.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### No shell in definitions
**Decision**: Definitions are argument lists with placeholders; agy and kimi use `prompt: flag:-p` with plain argv instead of fab's `sh -c '… -p "$(cat)"'` wrapper.
**Why**: Avoids quoting hazards and keeps the format data-only; delivering the prompt belongs to the launcher, not the definition.
**Rejected**: Porting fab's shell strings verbatim — it reintroduces quoting hazards and contradicts the data format.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### One list rule for `extends`
**Decision**: `start`, `run` and `can.effort` all use "absent inherits, present replaces".
**Why**: One rule is predictable, and replacing with an empty list is the only way a child can drop a parent's headless form.
**Rejected**: Treating an empty list as absent for some fields — `run: []` could not remove `run`, and `can.run` would keep claiming a headless form that has no command.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### A same-named user file replaces, not merges
**Decision**: A user file named like a shipped definition replaces it entirely; partial changes use `extends` under a new name.
**Why**: Merging a same-named file would be a second override mechanism next to `extends`.
**Rejected**: Implicit per-field merge over the shipped file — two ways to say the same thing, and a user file would silently inherit changes from later gig releases.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### Kimi ships no model
**Decision**: The shipped kimi definition sets no model for any role.
**Why**: `kimi -m` takes an alias from the user's own `~/.kimi-code/config.toml`, so no shipped id works everywhere; the empty `{model}` drops `-m` and kimi uses its configured default.
**Rejected**: Shipping one machine's alias (an openrouter id or a managed `kimi-code/…` alias) — it fails on every other install.
*Introduced by*: 261201-k9eh-cli-definitions-roles-who

### pi ships no model and no effort
**Decision**: The shipped pi definition sets no model and no effort for any role, and writes `--model {model} --thinking {effort}` so each empty placeholder drops its own flag pair.
**Why**: pi is provider-agnostic: `--model` takes `provider/id` and the models it lists depend on the providers the person has signed in to, so no shipped id works everywhere. pi keeps its own `defaultProvider`, `defaultModel` and `defaultThinkingLevel` settings, and the existing empty-placeholder rule already produces a valid `pi` argv with neither flag.
**Rejected**: Shipping one machine's provider and model, which fails on every other install; a pi-specific argv builder, which Constitution V rules out.
*Introduced by*: 261211-d39m-ship-pi-agent-cli

### `discover` is replaced whole through `extends`
**Decision**: A child's `discover`, when present (even `{}`), replaces the parent's entirely; when absent the child inherits it.
**Why**: It is the same "absent inherits, present replaces" rule the lists use, and `{}` is the only way a child can switch off an inherited discovery; a field-level merge of `reader` and `argv` would make "both set" reachable by inheritance.
**Rejected**: Merging `reader` and `argv` across the chain.
*Introduced by*: 261202-51oe-gig-models-discovery-cache

### New definition facts are replaced whole through `extends`
**Decision**: `process`, `skills` and `screen` follow the `discover` rule: absent inherits, present replaces whole. `verified` is child-wins.
**Why**: One "absent inherits, present replaces" rule across every structured key is predictable, and a per-field merge of patterns or directory lists has no obvious meaning.
**Rejected**: Per-field merge like `can`, which makes it impossible to drop an inherited glyph or directory.
*Introduced by*: 261205-dl36-agent-cli-definition-facts

### Skills directories carry the CLI's own home variable inline
**Decision**: Each `skills.dirs` entry is one string in the grammar `~/…`, `/…` or `${NAME:-default}/…`, expanded at call time.
**Why**: It covers CLAUDE_CONFIG_DIR, CODEX_HOME, COPILOT_HOME, KIMI_CODE_HOME and XDG_CONFIG_HOME without extra keys, and the form is familiar from the shell. Reading an agent's home variable is a fact about that agent, not a gig preference (Constitution VI).
**Rejected**: A separate `home: {env, default}` key plus a `{home}` placeholder, which adds a key and a placeholder before GB and GC need them.
*Introduced by*: 261205-dl36-agent-cli-definition-facts

### Screen chip patterns match the whitespace-stripped capture
**Decision**: `paste_chips` and `image_chips` are RE2 patterns over the capture with all whitespace removed, ported verbatim from hexokit.
**Why**: hexokit's echo probe consumes exactly this form, so moving the data into definitions does not change its behavior.
**Rejected**: Patterns over the rendered line with spaces, which every consumer that strips whitespace would have to rewrite.
*Introduced by*: 261205-dl36-agent-cli-definition-facts

### Declarative `screen.layouts` and `screen.dialogs` alongside `screen.composer`
**Decision**: Add `layouts` and `dialogs` to `clis.Screen` while keeping `composer` intact.
**Why**: Constitution Principle V (*Agent CLIs Are Data*) requires per-CLI screen characteristics to live in YAML data rather than caller code; keeping `composer` preserves backward compatibility for existing consumers.
**Rejected**: Replacing `screen.composer` outright (breaks older callers reading `screen.composer`) or adding a `gig screen` subprocess command (adds per-frame subprocess overhead to callers' tight probe loops).
*Introduced by*: 261211-x4gw-screen-layouts-and-pi-facts

### Unset env reference fails the launch
**Decision**: An `env` reference to an unset or empty variable is exit 1 before the agent starts, naming both variables and never a value.
**Why**: An agent pointed at a second provider without its key boots unauthenticated or against the wrong endpoint; failing early with the variable's name is actionable, and Constitution VII forbids printing values.
**Rejected**: Warning and skipping `NAME` — the cause hides in a warning while the agent misbehaves.
*Introduced by*: 261201-az12-gig-start-run

### Chat facts are data, with named readers for code
**Decision**: Each CLI's chat id grammar, locate strategy, live check, resume and fork argv are definition keys. Where reading a CLI's own files needs code, the definition names a built-in reader (`claude`, `codex`, `copilot`, `gemini`, `kimi`, `agy`, `pi`) and data selects it.
**Why**: Constitution V — how a CLI keeps and reopens its chats varies per CLI and drifts with its releases, so it belongs in data a user can override. A named reader keeps the unavoidable file logic in one place.
**Rejected**: Per-CLI reader code selected by name, and a generic glob in the definition, which cannot express an index file, a cwd header or a filename convention.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### Chat capabilities are derived, not declared
**Decision**: `can.resume` and `can.fork` are true exactly when `chat.resume` / `chat.fork` is set; an explicit value that disagrees invalidates the definition.
**Why**: One fact held once cannot drift between the capability flag a caller reads and the argv the launcher appends.
**Rejected**: Trusting the written flag, so a stale `resume: false` would hide a working resume, and dropping the key entirely, which would break user files that still write it.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork
