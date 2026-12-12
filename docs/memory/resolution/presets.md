---
type: memory
description: "Preset formats, shipped role defaults, the built-in preset mark, precedence and inheritance. Covers strict JSON replacement, validation and previews, shared effort choices and refusals, atomic writes, copy descriptions, rename diagnostics and preset references."
---
# Presets

**Domain**: resolution

## Overview

A preset assigns an agent CLI, model and effort to roles. It is the only configuration gig saves (Constitution VI): a scope stores a preset name and nothing else — the machine's `config.yaml`, a repo's `gig.yaml`, a context hook's answer — and one preset is active per lookup. Loading, flattening, validation and writes live in `src/internal/presets`; `config.yaml` handling and the atomic-write helper live in `src/internal/config`. The resolver steps that select and read a preset are in [roles-and-resolver](/resolution/roles-and-resolver.md), and a context hook can name the preset for a lookup ([context-hooks](/resolution/context-hooks.md)); the CLI definitions a preset names are in [agent-cli-definitions](/resolution/agent-cli-definitions.md); the commands are in [commands](/cli/commands.md).

## Requirements

### Requirement: Preset format
A preset SHALL be a YAML document with exactly the keys `description` (string), `extends` (one preset name) and `roles` (map of role name to `{cli?, model?, effort?}`, every field optional). Decoding is strict: an unknown key or a wrong type is invalid. Preset names, role names and the `extends` target follow `^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$` (`roles.ValidName`).

```yaml
description: Session and orchestrator on Claude Code; worker and review on Codex; fast on Kimi
extends: claude
roles:
  worker: { cli: codex }
  fast: { cli: kimi }
```

### Requirement: JSON input for preset replacement

`put` and `put --check` SHALL read exactly one UTF-8 JSON object from stdin. Only space, tab, line feed and carriage return may surround the object. The input accepts the preset's `description`, `extends` and `roles` keys, with role entries containing optional `cli`, `model` and `effort`. Empty input, an unknown key, a decoding error, invalid UTF-8, a non-object or data after the object is an exit 2 usage error. A form feed or nonbreaking space outside the object counts as data. These refusals leave an existing preset intact.

### Requirement: Shipped presets
Six presets SHALL be embedded in the binary (`src/internal/presets/shipped/*.yaml`) and are read-only:

| Preset | Contents |
|---|---|
| `antigravity` | `roles: { session: { cli: agy, model: gemini-4-neon, effort: high }, orchestrator: { cli: agy, model: gemini-4-hydrogen, effort: medium }, worker: { cli: agy, model: gemini-4-hydrogen, effort: high }, review: { cli: agy, model: gemini-4-neon, effort: high }, fast: { cli: agy, model: gemini-3.8-flash, effort: low } }` |
| `claude` | `roles: { session: { cli: claude }, worker: { cli: claude } }`; the default when nothing names a preset |
| `codex` | `roles: { session: { cli: codex }, worker: { cli: codex } }` |
| `claude-codex-kimi` | `extends: claude`, `roles: { worker: { cli: codex }, fast: { cli: kimi } }` |
| `pi-gemini` | `roles: { session: { cli: pi, model: google-vertex/gemini-4-neon, effort: high }, orchestrator: { cli: pi, model: google-vertex/gemini-4-hydrogen, effort: medium }, worker: { cli: pi, model: google-vertex/gemini-4-hydrogen, effort: high }, review: { cli: pi, model: google-vertex/gemini-4-neon, effort: high }, fast: { cli: pi, model: google-vertex/gemini-3.8-flash, effort: low } }` |
| `opencode-muse` | `roles: { session: { cli: opencode, model: openrouter/meta/muse-spark-1.3 }, orchestrator: { cli: opencode, model: openrouter/meta/muse-spark-1.3 }, worker: { cli: opencode, model: openrouter/meta/muse-spark-1.3 }, review: { cli: opencode, model: openrouter/meta/muse-spark-1.3 }, fast: { cli: opencode, model: openrouter/meta/muse-glimmer-30b } }` |

The descriptions are `Antigravity (agy) with Gemini models`, `Claude Code for session and worker; the built-in default`, `OpenAI Codex for session and worker`, `Session and orchestrator on Claude Code; worker and review on Codex; fast on Kimi`, `pi coding agent with Gemini models` and `OpenCode with Meta Muse models`.

These are the five shipped roles' values with no flags.

| Preset | session | orchestrator | worker | review | fast |
|---|---|---|---|---|---|
| `antigravity` | agy gemini-4-neon/high | agy gemini-4-hydrogen/medium | agy gemini-4-hydrogen/high | agy gemini-4-neon/high | agy gemini-3.8-flash/low |
| `claude` | claude opus/high | claude sonnet/medium | claude sonnet/high | claude opus/high | claude sonnet/medium |
| `codex` | codex gpt-6.3-astra/high | codex gpt-6.3-astra/medium | codex gpt-6.3-astra/high | codex gpt-5.6-sol/xhigh | codex gpt-5.6-luna/low |
| `claude-codex-kimi` | claude opus/high | claude sonnet/medium | codex gpt-6.3-astra/high | codex gpt-5.6-sol/xhigh | kimi, no model or effort |
| `pi-gemini` | pi google-vertex/gemini-4-neon/high | pi google-vertex/gemini-4-hydrogen/medium | pi google-vertex/gemini-4-hydrogen/high | pi google-vertex/gemini-4-neon/high | pi google-vertex/gemini-3.8-flash/low |
| `opencode-muse` | opencode openrouter/meta/muse-spark-1.3, no effort | opencode openrouter/meta/muse-spark-1.3, no effort | opencode openrouter/meta/muse-spark-1.3, no effort | opencode openrouter/meta/muse-spark-1.3, no effort | opencode openrouter/meta/muse-glimmer-30b, no effort |

`claude`, `codex` and `claude-codex-kimi` assign CLIs to roles and let the CLI definition supply model and effort defaults. `antigravity`, `pi-gemini` and `opencode-muse` set explicit role models (and efforts on `antigravity` and `pi-gemini`).

`presets.Default` names `claude`, the built-in fallback. Every `gig preset ls --json` row SHALL carry a `builtin` boolean that is true only for the preset named by `presets.Default`. The `default` boolean independently marks the preset selected in `config.yaml`. Both can be true on the same row. See [preset results](/cli/json-envelope.md#requirement-gig-preset-results).

### Requirement: Locations and name precedence
Presets come from three places: user presets at `~/.config/gig/presets/<name>.yaml` (one per file, the file stem is the name), repo presets from the `presets:` map of the nearest `gig.yaml`, and the shipped set. A name defined in more than one place resolves user, then repo, then shipped; the shadowed definition is not listed anywhere.

Shipped names SHALL be reserved in every source. A user file or repo entry named `antigravity`, `claude`, `codex`, `claude-codex-kimi`, `opencode-muse` or `pi-gemini` is ignored with the warning `preset "<name>" in <path> ignored: shipped presets cannot be redefined`, so a shipped name always means the shipped preset.

#### Scenario: Shipped name in a repo
- **GIVEN** a repo `gig.yaml` with `presets: { claude: { roles: { worker: { cli: codex } } } }`
- **WHEN** `gig who worker --preset claude` runs there
- **THEN** the worker resolves to `claude` and a warning says the repo definition is ignored

#### Scenario: User beats repo
- **GIVEN** a user preset `team` and a repo preset `team` that differs
- **WHEN** `gig who worker --preset team` runs in the repo
- **THEN** the user definition is used

### Requirement: Fail-open reading
The loader SHALL skip a user file that fails parsing or contains an unknown key or wrong type, or whose stem is an invalid name. It warns with `skipping <path>: …`. An invalid entry of a repo's `presets:` map is skipped with `skipping preset "<name>" in <path>: …`. Read-time validation covers structure and chain integrity. Checks for assigned roles, CLI definitions and effort choices run on writes. Resolving a role whose CLI is undefined reports `unknown CLI`. A preset document omits that role and reports the error as a warning. See [preset results](/cli/json-envelope.md#requirement-gig-preset-results).

### Requirement: `extends` flattening
Flattening SHALL be child over parent per field: `description` is the child's own; for each role, each of `cli`, `model` and `effort` is the child's when set, else the parent's, recursively; role maps merge by key. Parents are looked up in the combined namespace (user, repo, shipped). A chain is at most 5 presets long, counting the child (`a→b→c→d→e` works, six does not).

On read, a missing parent, a cycle or a chain longer than 5 makes that preset unusable: it is treated as undefined and a warning names the preset, its file when it has one, and the reason (`extends unknown preset "x"`, `extends cycle: a -> b -> a`, `extends chain is longer than 5 presets: …`). Lookup, `gig preset ls`, `show` and `--preset` do not see an unusable preset.

#### Scenario: Chain of five
- **GIVEN** user presets `p1 → p2 → p3 → p4 → claude`, `p2` setting `roles.worker.model: m2` and `p1` setting `roles.worker.cli: codex`
- **WHEN** `gig who worker --preset p1 --json` runs
- **THEN** cli is `codex` and model is `m2`

### Requirement: Machine default
The machine default SHALL be `~/.config/gig/config.yaml` with the single key `preset: <name>`. Any other key is ignored with the warning `<path>: key "x" ignored`; a file that cannot be read or parsed is skipped with a warning; a missing file means no machine default. A name it holds that is not a usable preset is skipped at selection time, not at read time.

### Requirement: Repo `gig.yaml`
The nearest `gig.yaml` SHALL be found by starting at the working directory and walking up to and including the git top level: the first directory holding a `.git` entry, file or directory, detected on the filesystem without running `git` (Constitution III). Outside a git repository only the working directory is checked. The nearest file wins; a `gig.yaml` above the git top level is never read.

It may hold `preset: <name>` and `presets: { <name>: <preset> }`. Any other top-level key is ignored with the warning `<path>: key "x" ignored`. gig never writes a repo's `gig.yaml`.

```yaml
preset: team
presets:
  team:
    extends: claude
    roles:
      review: { cli: codex, effort: high }
```

### Requirement: Write validation
Every preset write (`put`, `set`, `unset`, `cp`, `mv`) and `put --check` SHALL validate the candidate in this order after command-specific input checks.

1. Malformed input is a usage error (exit 2): a bad preset, role or `extends` name; a `model` that spans lines or exceeds 128 characters.
2. The name is not a shipped name (exit 1).
3. Every role key is a known role, shipped or registered by a tool (exit 1). For an unknown role, the diagnostic is `roles.<r>: "<r>" is not a known role (known: session, orchestrator, worker, review, fast)` with any registered names appended to the list in alphabetical order. See [role-registration](/resolution/role-registration.md).
4. Every `cli` has a definition (exit 1).
5. `extends` names an existing user or shipped preset (exit 1). A preset defined only in a repo's `gig.yaml` is refused with `preset "x" is defined only in <path>; user presets can extend only user or shipped presets`.
6. The chain has no cycle and is at most 5 long, and so are the chains of the existing user presets that extend the one written (exit 1): `preset "d" would become unusable: …`.
7. For each non-empty effort in the flattened preset, the effective CLI is the first name set for the role or its fallback role, with `claude` as the default. The effort check accepts the value if that CLI has no definition, if its `can.effort` is empty, or if `can.effort` contains the value, regardless of model. Otherwise it accepts the value only if the cached row for the role's model on that CLI lists it. An effort that fails the check is an operational error (exit 1).

The cache check uses the flattened preset's `roles.<role>.model` when set. Otherwise it uses the effective CLI definition's entry for the role, with the parent's entry used only if the role entry is absent. This is the same [definition role-entry rule that lookup uses](/resolution/roles-and-resolver.md#requirement-model-and-effort). With no model, only the definition's effort list applies.

The check uses a [read-only cache lookup](/resolution/model-discovery.md#requirement-preset-documents-and-validation-read-the-cache). It accepts a cache entry of any age for the current discovery spec. No discovery spec, no usable state directory, a missing or unreadable entry, corrupt data, a different schema or discovery spec, and a missing model all leave `can.effort` as the only source of accepted levels. These cases produce no cache error or warning.

For CLIs that declare effort levels, `presets.EffortOffers` builds both the document's `options.<role>.efforts` and the validator's `offers:` list. It starts with `can.effort` in definition order and appends each additional effort from the cached row for the effective model in row order. For CLIs with empty or missing `can.effort`, validation accepts any effort and the options array is `[]`, regardless of cache contents. The rule uses the declared levels independently of placeholders in the launch commands.

The refusal is `roles.<role>.effort: CLI "<cli>" does not offer effort "<effort>" (offers: <list>)`. A CLI with a discovery reader or command gets the suffix `; gig models <cli> lists each model's efforts`. Field-specific refusals identify the field in the [error envelope](/cli/json-envelope.md#requirement-error-envelope). A refused validation leaves the files intact.

#### Scenario: Refused write leaves the file alone
- **GIVEN** an existing `presets/mine.yaml`
- **WHEN** `gig preset put mine` is fed an unknown CLI, an unknown role, an effort rejected by rule 7, a 129-character model, a missing parent, a self-cycle, a six-long chain or a repo-only parent
- **THEN** each exits non-zero (2 for the model, 1 for the rest) and the file's bytes are unchanged

#### Scenario: A cached effort applies to its model
- **GIVEN** a valid Codex cache entry that lists `ultra` for `gpt-6.2-sol` and omits it for `gpt-6-luna`
- **WHEN** a preset write sets a Codex role's effort to `ultra`
- **THEN** the write succeeds for `gpt-6.2-sol` and exits 1 for `gpt-6-luna`

### Requirement: Stored and checked preset documents

Successful `put`, `set`, `unset`, `cp` and `mv` return the [preset document](/cli/json-envelope.md#requirement-gig-preset-results) for the stored state when requested with `--json`. `put --check` runs the same normalization and validation up to the save and returns the document for the draft state. It leaves the config and state directories intact. For both modes, the document resolves roles and gathers preset diagnostics from the candidate state. Repairing a preset clears the diagnostics resolved by that repair, including for dependent presets. Diagnostics for unrelated files remain part of the response.

### Requirement: Exit-code split
Malformed input — a bad name, a bad field path, bad JSON, an unknown JSON key, an over-long or multi-line model, a wrong argument count — SHALL be a usage error (exit 2). A well-formed value that refers to something missing or forbidden — a shipped name, an unknown CLI, role or preset, an effort not offered, a cycle, a chain too long, an existing target, a preset still extended — SHALL be an operational error (exit 1).

### Requirement: Unknown preset names
`presets.Set.UnknownError` returns an operational error (exit 1) with the message `unknown preset "P" (known: <sorted usable names>)`. When the name has a [near miss](/cli/commands.md#requirement-near-miss-suggestions), it inserts `; did you mean "<name>"?` immediately before the list. The candidates are all usable preset names from `Set.Names()` in alphabetical order, including shipped, user and repo presets.

This error applies to `--preset` on `who`, `who --all`, `start` and `run`, to `gig preset show` and `use`, to a missing source in `cp` and `mv`, and to a missing target in `rm`. `gig preset set` and `unset` create a user preset when the supplied name is missing.

#### Scenario: Near miss of a usable preset
- **GIVEN** only the shipped presets
- **WHEN** `gig who --all --preset claude-codex-kim` runs
- **THEN** exit 1 and stderr reports `gig: unknown preset "claude-codex-kim"; did you mean "claude-codex-kimi"? (known: antigravity, claude, claude-codex-kimi, codex, opencode-muse, pi-gemini)`

### Requirement: Atomic writes and stable format
Every file gig writes is replaced atomically: a temp file in the same directory, then `rename` over the target, creating `presets/` and the root as needed (`config.AtomicWrite`). Preset files are YAML in a stable key order: `description`, `extends`, `roles` (shipped roles in shipped order, then the rest alphabetically), and `cli`, `model`, `effort` within a role. Hand-written comments in a user preset are not preserved by a write. Writes go only under `~/.config/gig/`; the name rule keeps `<name>` from traversing out of `presets/`.

### Requirement: Copy descriptions

`cp` SHALL copy raw `extends` and `roles` and validate the resulting user preset before writing it. Its description defaults to `Copy of <from>` for any source. An explicit `--description` supplies a nonempty replacement. An empty argument is a usage error on `description` before source and destination checks.

### Requirement: `mv`, `rm` and references
`mv` SHALL write the new file, repoint every reference, then remove the old file; each file replace is atomic. The references are `config.yaml` when it named the old name and the `extends` of every user preset that named it. A repo's `gig.yaml` is never touched.

Only the renamed preset goes through effort validation. The dependent presets that `mv` repoints keep their flattened role settings and are subject only to chain checks.

The `mv --json` document and warnings reflect the full post-move namespace. The destination user entry takes precedence at its name. Removing the source user entry reveals any repo definition under the source name. Repointed user presets and the updated machine default participate in resolution. When the move repoints the default, the document carries `default: true`. Warnings match an immediate `show --json` of the destination from the same directory with the same files.

`rm` SHALL refuse (exit 1, naming them) while any user preset extends the target. When `config.yaml` named it, the file is removed and the warning `machine default "x" cleared` is emitted.

`mv` and `rm` refuse shipped names and presets defined only in a repo's `gig.yaml` (exit 1). `mv` also refuses a target that is a shipped name or an existing user preset.

#### Scenario: A repo preset extends the old user name

- **GIVEN** a user preset `sample` and a repo preset `team` extending it, with no repo definition for `sample`
- **WHEN** `gig preset mv sample renamed --json` runs
- **THEN** `warnings` reports that `team` is unusable because its parent `sample` is undefined, and `gig.yaml` remains intact

### Requirement: Machine default accepts user or shipped presets only
`use` SHALL accept only a usable user or shipped preset; a repo-only preset is refused with `preset "x" is defined only in <path>; the machine default must be a user or shipped preset`. `use --clear` removes `config.yaml` (its only key) and succeeds when it is absent.

## Design Decisions

### Shipped preset names are reserved in every source
**Decision**: A user file or repo `gig.yaml` entry named after a shipped preset is ignored with a warning; `antigravity`, `claude`, `codex`, `claude-codex-kimi`, `opencode-muse` and `pi-gemini` always mean the shipped presets.
**Why**: One meaning per shipped name across every directory and UI.
**Rejected**: Letting a repo shadow a shipped name — `claude` would mean different things in different repos.
*Introduced by*: 261201-s9gn-presets-extends-preset-commands

### User-level references accept only user or shipped presets
**Decision**: `gig preset use` and write-time `extends` validation refuse a preset that only a repo's `gig.yaml` defines.
**Why**: The machine default and user presets apply in every directory; a repo preset exists only inside that repo.
**Rejected**: Validating against whatever is visible from the current directory — the reference would dangle everywhere else.
*Introduced by*: 261201-s9gn-presets-extends-preset-commands

### `mv` repoints, `rm` refuses while extended
**Decision**: `mv` rewrites `config.yaml` and user presets' `extends`; `rm` clears a matching `config.yaml` with a warning and refuses while any user preset extends the target.
**Why**: gig owns those files, so a rename should not leave dangling references; deleting a parent would silently break its children.
**Rejected**: Refusing `mv` while referenced (forces callers into multi-step dances) and ignoring references (dangling names fall through silently).
*Introduced by*: 261201-s9gn-presets-extends-preset-commands

### Repo discovery walks the filesystem for `.git`
**Decision**: The git top level is the first ancestor with a `.git` entry; no `git` subprocess runs.
**Why**: Constitution III — the resolve path must be fast and must not depend on a tool being installed.
**Rejected**: `git rev-parse --show-toplevel` — a subprocess on every lookup.
*Introduced by*: 261201-s9gn-presets-extends-preset-commands

### Read is structural and fail-open, write is referential
**Decision**: Loading checks only structure and chain integrity and skips what fails with a warning; CLI, role, effort and parent existence are checked when writing.
**Why**: A broken preset file must never stop an agent from starting (Constitution III), while a write is the one moment a caller can be told no.
**Rejected**: Failing reads on a dangling reference — one hand-edited file would break every lookup.
*Introduced by*: 261201-s9gn-presets-extends-preset-commands

### Effort is checked against the effective CLI
**Decision**: A write validates effort against the CLI the role uses after flattening and applying the CLI selection rule (s9gn). If that CLI lists levels and omits the value, the write accepts it when the cached model list has it for the role's model.
**Why**: A role can inherit its CLI or use the fallback role's CLI. Model-level validation accounts for the effort levels of the effective model.
**Rejected**: Checking only an explicitly assigned CLI would skip inherited or fallback CLIs. Widening the shipped `can.effort` lists would offer model-specific efforts for every model. Warning on a write would save typos.
*Introduced by*: 261203-4z3w-effort-checks-warning-preset-writes

### Cache availability can affect preset writes
**Decision**: The model cache extends the accepted list for CLIs that declare `can.effort`. Without a usable entry, a write containing a cache-only effort is refused. The same check applies to edits to another field of a preset that stores that effort. Loading and role resolution remain available independently of write validation.
**Why**: The cache supplies per-model efforts without running discovery during a write.
**Rejected**: Running discovery during writes would add latency and could depend on the network. Storing accepted efforts in the preset or config would duplicate the cache.
*Introduced by*: 261203-4z3w-effort-checks-warning-preset-writes

### Preset documents and refusal messages share the effort list

**Decision**: A nonempty `can.effort` enables both preset effort validation and the options list. Both use `presets.EffortOffers` for the ordered union of declared and cached levels.
**Why**: An editor can offer the values the preset validator accepts, including those for an inherited effective model.
**Rejected**: Gating the options list on the launch command's `{effort}` placeholder can disagree with validation of a CLI's declared levels.
*Introduced by*: 261204-c2a6-preset-write-contract

### Stored and checked documents share an in-memory overlay

**Decision**: `presets.Set.AfterWrite` overlays the candidate on the loaded set and recomputes inheritance and preset warnings. For a move it also applies the source removal, repo fallback, repointed user definitions and machine-default update.
**Why**: Real writes and previews use the same resolution and diagnostics path. Preset inheritance checks see the complete resulting namespace after a move.
**Rejected**: Reloading from disk after a save requires a separate preview path. Adding only the destination of a move leaves stale inheritance relationships in the result.
*Introduced by*: 261204-c2a6-preset-write-contract

### Preset input is checked as UTF-8 and consumed in full

**Decision**: The shared put parser checks the original bytes for UTF-8, trims JSON whitespace and requires end of input after decoding the object.
**Why**: A write replaces the whole preset using exactly one complete input object. The preview applies the same byte-level rules.
**Rejected**: Unicode whitespace trimming and permissive decoding can accept invalid input before a replacement.
*Introduced by*: 261204-c2a6-preset-write-contract

### One atomic-write helper for every file
**Decision**: `config.AtomicWrite` serves preset files and `config.yaml`.
**Why**: A reader (another process, a UI) never sees a partial file, and a failed write leaves the old one intact.
**Rejected**: Writing in place — a crash mid-write corrupts the only saved choice.
*Introduced by*: 261201-s9gn-presets-extends-preset-commands
