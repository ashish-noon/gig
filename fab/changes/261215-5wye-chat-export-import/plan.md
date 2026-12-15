# Plan: Portable Agent Chat Export and Import

**Change**: 261215-5wye-chat-export-import
**Intake**: `intake.md`

## Requirements

### Governance: Constitution Amendments

#### R1: Amend Constitution Principles X and XI
`fab/project/constitution.md` SHALL be amended (Governance version `1.8.0` → `1.9.0` with amendment comment):
- **Principle X** SHALL retain the strict no-read/no-copy ban for passive commands (`chat path`, `chat ls`, `chat stats`) and explicitly permit `gig chat export`, `gig chat export render`, and `gig chat import` to read, normalize, render, and store private (`0700`/`0600`) snapshot bundles under gig's state home (`<state>/gig/exports/`), while forbidding conversation text from appearing in logs, diagnostics, error messages, or telemetry.
- **Principle XI** SHALL keep agent CLI configuration writes exclusive to `gig events` and add one explicit exception: `gig chat import` MAY create a new session file (with a freshly minted session ID, written atomically, never overwriting an existing session or modifying CLI configuration) in a target CLI's native session store.

- **GIVEN** `fab/project/constitution.md` at version `1.8.0`
- **WHEN** the constitution is amended for this change
- **THEN** Principles X and XI reflect the exact narrow boundaries for `gig chat export` / `import` / `export render`
- **AND** the Governance version is `1.9.0` with a dated changelog comment

### Resolution: Agent CLI Definition Capabilities

#### R2: Data-Driven `chat.export` and `chat.import` Definition Facts
`src/internal/clis` SHALL support optional `chat.export` (`{reader: <name>}`) and `chat.import` (`{reader: <name>}`) keys on `clis.Chat`, flattened through `extends` and validated against known built-in sets (`export`: `claude`, `codex`, `pi`, `copilot`, `opencode`, `kimi`, `agy`; `import`: `claude`, `codex`, `pi`, `copilot`), failing open with a warning on invalid user overrides. `clis.Can` (in `gig clis --json --full` and `gig clis show --json`) SHALL derive `export` and `import` booleans from those keys. Shipped YAMLs (`src/internal/clis/shipped/*.yaml`) SHALL declare `export` on all 7 non-gemini CLIs and `import` on `claude`, `codex`, `pi`, and `copilot`, leaving `gemini.yaml` without either key.

- **GIVEN** the shipped CLI definitions
- **WHEN** `gig clis --json --full` runs
- **THEN** `claude`, `codex`, `pi`, and `copilot` report `can.export: true` and `can.import: true`; `opencode`, `kimi`, and `agy` report `can.export: true` and `can.import: false`; `gemini` reports `can.export: false` and `can.import: false`
- **AND** a user override with an unknown `chat.export.reader` or `chat.import.reader` is skipped with a warning (fail-open)

### Resolution: Snapshot Store, Canonical Schema, Archives, Redaction & Lineage

#### R3: Snapshot Store, `YYMMDD-xxxxxx` IDs, and Bundle Layout
`src/internal/chats` SHALL store immutable snapshots under `${XDG_STATE_HOME:-$HOME/.local/state}/gig/exports/<id>/` with hardened directory ownership and permissions (`0700` dirs, `0600` files, rejecting symlinks or foreign-owned directories, strictly separate from `<state>/gig/chats/<cli>/`). Each snapshot ID SHALL match `^[0-9]{6}-[0-9a-z]{6}$` (UTC date + 6 cryptographically random lowercase base36 chars) and be created exclusively (retrying up to 64 times on collision, never overwriting an existing snapshot). Each bundle SHALL contain:
- `manifest.yaml` (`schema: 1`, `id`, `exported_at`, `origin {cli, id, cwd, host, model}`, optional `parent`, `turn_count`, `digest` as `sha256:<hex>` of `transcript.jsonl`, `redacted`, `has_native`, `has_summary`, `native_files`)
- `transcript.jsonl` (canonical provider-neutral JSONL turns: `{seq, ts, role, model, parts}` where `role` ∈ `{user, assistant, system}` and `parts` ∈ `{text, thinking, tool_use, tool_result}`, preserving full tool inputs and outputs and stripping cryptographic thinking signatures)
- `native/` (copied source CLI file(s) unless `--no-native`)
- optional `summary.md` (present only when supplied via `--summary <file|->`, valid non-empty UTF-8 up to 1 MiB)

- **GIVEN** a valid local Claude chat
- **WHEN** exported with `gig chat export claude:<id>`
- **THEN** a new `0700` directory `<state>/gig/exports/<YYMMDD-xxxxxx>/` is created containing `0600` `manifest.yaml`, `transcript.jsonl`, and `native/session.jsonl`
- **AND** `manifest.yaml`'s `digest` equals the SHA-256 of `transcript.jsonl` and `exported_at` is UTC RFC3339

#### R4: Opt-In Redaction, Portable `.tar.gz` Archives, and Fail-Open Lineage
- **Default lossless fidelity + `--redact`**: Raw content SHALL be preserved verbatim by default (`redacted: false`). When `--redact` is passed, gig SHALL scrub common credential patterns (AWS `AKIA...`, GitHub `ghp_/gho_/ghs_/ghu_/github_pat_`, API keys `sk-...`/`AIza...`, Bearer tokens, PEM private key blocks, `password=/token=/secret=` values) with `[REDACTED]` across `transcript.jsonl`, `summary.md`, and `native/`, and record `redacted: true`.
- **Portable `.tar.gz` (`--out <file.tar.gz>`)**: `export` with `--out` SHALL both save to `<state>/gig/exports/<id>/` AND atomically write a `.tar.gz` archive rooted at `<id>/` (`0700`/`0600` modes). `import` given a `.tar.gz` or external bundle directory SHALL validate against path traversal (`..`), absolute paths, symlinks, non-regular entries, oversized archives (> 128 MiB uncompressed), invalid manifest/ID, and SHA-256 digest mismatch before stashing into `<state>/gig/exports/<id>/`. If `<id>` already exists locally with a matching digest, reuse it; if the digest differs, refuse with exit 1.
- **Lineage (`.lineage.jsonl`)**: When `import` creates a native session `<cli>:<new-id>` from export `<id>`, gig SHALL append `{"chat":"<cli>:<new-id>","export_id":"<id>","imported_at":"..."}` to `<state>/gig/exports/.lineage.jsonl` (`0600`, under bounded flock). Subsequent `export <cli>:<new-id>` SHALL populate `manifest.yaml`'s `parent` from the newest matching record; a missing or corrupt `.lineage.jsonl` SHALL be ignored fail-open.

- **GIVEN** a chat exported with `--out /tmp/chat.tar.gz` and transferred to another `$HOME`
- **WHEN** `gig chat import /tmp/chat.tar.gz --cli codex` runs on the destination `$HOME`
- **THEN** the archive is validated and unpacked into `<state>/gig/exports/<id>/`, a new Codex session is created, and `.lineage.jsonl` records `codex:<new-id> → <id>`
- **AND** re-exporting `codex:<new-id>` sets `parent: <id>` in the new snapshot's manifest

### Resolution: Export Readers & Markdown Renderer

#### R5: Canonical Export Readers for All 7 Non-Gemini CLIs
`src/internal/chats` SHALL implement bounded (≤ 64 MiB) export readers normalizing native transcripts into canonical `transcript.jsonl` + `native/` copies for all 7 non-gemini shipped CLIs: `claude`, `codex`, `pi`, `copilot`, `opencode`, `kimi`, and `agy`. Each reader SHALL extract turns in chronological order with full `tool_use` inputs and `tool_result` outputs, plain unsigned `thinking` text, timestamps, `cwd`, and last observed `model`. A CLI without `chat.export` (such as `gemini`) SHALL fail with exit 1 naming the CLI.

- **GIVEN** fixture chats for each of `claude`, `codex`, `pi`, `copilot`, `opencode`, `kimi`, and `agy` containing user turns, assistant turns, thinking text, tool calls, and tool results
- **WHEN** each chat is exported via `gig chat export <cli>:<id>`
- **THEN** each produces a valid `manifest.yaml`, non-empty canonical `transcript.jsonl` preserving full tool inputs and outputs, and raw `native/` copy
- **AND** `gig chat export gemini:<uuid>` exits 1 reporting that gig cannot export gemini chats

#### R6: Markdown Renderer (`export render`)
`src/internal/chats` SHALL render any stored snapshot into clean, human- and agent-readable Markdown (`## Summary` when `summary.md` exists, metadata header with export ID/origin/cwd/model, and ordered `## User` / `## Assistant` / `## System` sections preserving full tool call inputs and outputs in fenced blocks).

- **GIVEN** a stored snapshot `<id>` with canonical turns and an optional `summary.md`
- **WHEN** `gig chat export render <id>` runs
- **THEN** stdout contains formatted Markdown including the summary, user/assistant text, and full tool inputs and outputs

### Resolution: Import Writers & Prompt Fallback

#### R7: Same-CLI Native Import and Cross-CLI Canonical Import (`claude`, `codex`, `pi`, `copilot`)
`src/internal/chats` SHALL implement `--mode auto|native|canonical|prompt` (default `auto`):
- **`native` mode** (same CLI as `origin.cli`, `has_native: true`, target has `chat.import`): mints a fresh RFC 4122 UUIDv4, copies `native/` losslessly into the target CLI's session store under `--cwd` (default `os.Getwd()`, resolved absolute), remaps session ID and `cwd` (and project-path slug where applicable), and writes atomically without overwriting existing files.
- **`canonical` mode** (target has `chat.import`: `claude`, `codex`, `pi`, `copilot`): mints a fresh UUIDv4 and synthesizes a schema-valid target-native session file from `transcript.jsonl` (prepending `summary.md` when present), folding **full tool inputs and outputs** cleanly into message turns without emitting foreign tool-call schemas or unsigned cryptographic thinking blocks.
- Every session written by `native` or `canonical` mode SHALL immediately be located by `gig chat path <target>:<new-id>`.
- Requesting `--mode native` when `target != origin.cli` or `has_native == false`, or requesting `--mode canonical` for a CLI without `chat.import`, SHALL fail with exit 1.

- **GIVEN** a snapshot exported from `claude:<id1>` with user/assistant text and tool calls
- **WHEN** imported into `claude` (`--mode auto`), `codex`, `pi`, and `copilot` with `--cwd /tmp/repo`
- **THEN** `claude` uses `native` mode and `codex`, `pi`, `copilot` use `canonical` mode
- **AND** each minted `<target>:<new-id>` is immediately found by `gig chat path <target>:<new-id>` with valid native session syntax and full tool inputs/outputs preserved

#### R8: Prompt Fallback for Non-Writer CLIs
When `--mode auto` targets a CLI without `chat.import` (`kimi`, `opencode`, `agy`, `gemini`, or a custom CLI) or when `--mode prompt` is explicitly passed, `gig chat import` SHALL ensure the snapshot exists under `<state>/gig/exports/<id>/`, materialize `<state>/gig/exports/<id>/transcript.md` (`0600`) via the Markdown renderer, write nothing into the target CLI's store, and return `mode: "prompt"`, `chat: null`, `path: "<state>/gig/exports/<id>/transcript.md"`, `transcript_path`, `summary_path`, and a ready-to-use `prompt` string instructing the agent to load the transcript (and summary if present).

- **GIVEN** a stored snapshot `<id>`
- **WHEN** `gig chat import <id> --cli kimi --json` (or `--cli opencode` or `--cli claude --mode prompt`) runs
- **THEN** it exits 0 with `mode: "prompt"`, `chat: null`, a materialized `transcript.md` at `path`, and a non-empty `prompt` referencing that path
- **AND** nothing is written to `~/.kimi-code/` or `~/.claude/`

### CLI: Commands, Envelopes, Completions, Docs & PR Evidence

#### R9: `gig chat export` (`ls`, `show`, `rm`, `render`) and `gig chat import` Commands
`src/cmd/gig/` SHALL expose:
- `gig chat export <cli>:<id> [--summary <file|->] [--no-native] [--redact] [--out <file.tar.gz>] [--json]`
- `gig chat export ls [--limit N] [--json]`
- `gig chat export show <id> [--json]`
- `gig chat export rm <id> [--json]`
- `gig chat export render <id> [--format md] [--out <file>] [--json]`
- `gig chat import <id-or-path> --cli <target> [--cwd <dir>] [--mode auto|native|canonical|prompt] [--json]`

All commands SHALL follow gig's schema-1 JSON envelope (`--json`), exit-code contract (`0` success, `1` operational failure, `2` usage error — including missing `--cli`, unknown `--mode`, unknown `--format`, bad export ID, missing/malformed chat ref), near-miss CLI suggestions, and shell completions. `docs/site/skill.md` and `src/cmd/gig/skill.md` SHALL be updated and synced (`just sync-skill`), and `docs/demos/chat-export-import.demo` SHALL provide runnable PR evidence via `just demo`.

- **GIVEN** the built `gig` binary running against an isolated temp `$HOME`
- **WHEN** `chat export`, `chat export ls`, `chat export show`, `chat export render`, `chat import`, and `chat export rm` run in human and `--json` modes
- **THEN** stdout, stderr, exit codes, and schema-1 envelopes match the contracts and `just test` passes including skill-sync and help-dump checks

### Design Decisions

#### Separate portable snapshot IDs (`YYMMDD-xxxxxx`) from native chat refs (`<cli>:<id>`)
**Decision**: Mint an immutable `YYMMDD-xxxxxx` snapshot ID for every export under `<state>/gig/exports/<id>/`, recording `origin: {cli, id, ...}` in `manifest.yaml` and tracking cross-CLI lineage in fail-open `.lineage.jsonl`.
**Why**: Native IDs follow incompatible per-CLI grammars, cross-CLI import mints new native IDs, and snapshotting/forking across machines requires collision-free immutable checkpoint IDs without touching agent CLI stores.
**Rejected**: Reusing `<cli>:<id>` (breaks on cross-CLI resume and multi-point checkpoints) or HexoKit tab IDs (violates Constitution IV and breaks when one tab hosts multiple chats).
*Introduced by*: 261215-5wye-chat-export-import

#### Lossless same-CLI `native/` round-trip vs. safe cross-CLI `canonical` synthesis
**Decision**: Same-CLI import copies `native/` with `cwd` and session ID remapping (`mode: native`); cross-CLI import synthesizes native turns from canonical `transcript.jsonl` with full tool inputs and outputs folded into message text and unsigned thinking stripped (`mode: canonical`); CLIs without a writer fall back to `mode: prompt` pointing at materialized `transcript.md`.
**Why**: Preserves 100% fidelity when moving a CLI session across machines while preventing HTTP 400 rejections from mismatched tool schemas or invalid cryptographic thinking signatures when resuming across different CLIs, and guarantees every CLI has a working import path.
**Rejected**: Synthesizing raw foreign `tool_use` blocks or thinking signatures across CLIs (rejected by provider APIs); failing hard on CLIs without native writers.
*Introduced by*: 261215-5wye-chat-export-import

#### Decouple summary attachment from fast deterministic export
**Decision**: `gig chat export` performs zero LLM calls; `summary.md` is an optional sidecar supplied explicitly via `--summary <file|->` in addition to `transcript.jsonl`.
**Why**: Keeps `export` fast (milliseconds), deterministic, and offline (Constitution III), while supporting agent- or skill-authored handoff summaries alongside the full canonical transcript.
**Rejected**: Implicitly invoking `gig run fast` during export (slow, nondeterministic, costs tokens, and breaks offline/fail-open expectations).
*Introduced by*: 261215-5wye-chat-export-import

## Tasks

### Phase 1: Setup

- [x] T001 Amend `fab/project/constitution.md` Principles X and XI and bump Governance version `1.8.0` → `1.9.0` with changelog entry <!-- R1 -->
- [x] T002 Write failing tests in `src/internal/clis/chat_test.go` and implement `chat.export`/`chat.import` fields, validation, flattening, `can.export`/`can.import`, and shipped YAMLs in `src/internal/clis/definition.go`, `src/internal/clis/raw.go`, `src/internal/clis/flatten.go`, and `src/internal/clis/shipped/{claude,codex,pi,copilot,opencode,kimi,agy}.yaml` <!-- R2 -->

### Phase 2: Core Implementation

- [x] T003 Write failing tests and implement canonical transcript schema (`Turn`, `Part`), snapshot store (`<state>/gig/exports/<id>/`), `YYMMDD-xxxxxx` exclusive ID allocator, `manifest.yaml`, `--summary`, `--redact`, `.tar.gz` pack/unpack with security validation, and fail-open `.lineage.jsonl` in `src/internal/chats/bundle.go`, `src/internal/chats/archive.go`, `src/internal/chats/redact.go`, `src/internal/chats/lineage.go`, and `src/internal/chats/bundle_test.go` <!-- R3 --> <!-- R4 --> <!-- rework: avoid creating <state>/gig/exports/ on read-only lookups; handle symlinked external bundle dirs consistently in ImportExternalBundle -->
- [x] T004 Write failing tests and implement canonical export readers for all 7 non-gemini CLIs (`claude`, `codex`, `pi`, `copilot`, `opencode`, `kimi`, `agy`) plus `ExportChat` orchestration in `src/internal/chats/export_chat.go`, `src/internal/chats/export_parsers.go`, and `src/internal/chats/export_chat_test.go` <!-- R5 -->
- [x] T005 [P] Write failing tests and implement Markdown renderer (`RenderMarkdown`) in `src/internal/chats/render_md.go` and `src/internal/chats/render_md_test.go` <!-- R6 -->
- [x] T006 Write failing tests and implement `ImportChat`, same-CLI `native` writers, cross-CLI `canonical` writers (preserving full tool inputs/outputs) for `claude`, `codex`, `pi`, and `copilot`, and `prompt` fallback (materializing `transcript.md`) in `src/internal/chats/import_chat.go`, `src/internal/chats/import_writers.go`, and `src/internal/chats/import_chat_test.go` <!-- R7 --> <!-- R8 --> <!-- rework: chain parentId on pi v3 message entries in piWriter.WriteCanonical; add cross-CLI round-trip tests into claude covering claudeWriter.WriteCanonical; fix writeCopilotBundle cleanup/error-check/YAML-encoding -->

### Phase 3: Integration & Edge Cases

- [x] T007 Write failing binary CLI tests in `src/cmd/gig/chat_export_import_test.go` and wire `gig chat export` (`ls`, `show`, `rm`, `render`), `gig chat import`, human renderers in `src/internal/render/render.go`, and completions in `src/cmd/gig/complete.go`, `src/cmd/gig/chat.go`, `src/cmd/gig/chat_export.go`, and `src/cmd/gig/chat_import.go` <!-- R9 --> <!-- rework: remove duplicated writeRenderedFile from src/cmd/gig/chat_export.go by calling shared atomic write helper in internal/chats; fix duplicate warning print in chatExportCmd -->

### Phase 4: Polish

- [x] T008 Update `docs/site/skill.md`, run `just sync-skill` to sync `src/cmd/gig/skill.md`, add PR evidence demo `docs/demos/chat-export-import.demo`, and verify `just test` passes cleanly <!-- R9 -->

## Execution Order

- T001 and T002 run first (T002 provides `clis.Chat.Export`/`Import` constants used by T004 and T006).
- T003 blocks T004, T005, and T006.
- T004, T005, and T006 block T007.
- T007 blocks T008.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `fab/project/constitution.md` is at version `1.9.0` with updated Principles X and XI and changelog comment
- [x] A-002 R2: `gig clis --json --full` exposes `can.export` (true for all 7 non-gemini CLIs, false for `gemini`) and `can.import` (true for `claude`, `codex`, `pi`, `copilot`; false for `opencode`, `kimi`, `agy`, `gemini`) and fails open on invalid user overrides
- [x] A-003 R3: `gig chat export <cli>:<id>` creates an exclusive `0700` snapshot under `<state>/gig/exports/<YYMMDD-xxxxxx>/` with `0600` `manifest.yaml`, `transcript.jsonl`, `native/` (unless `--no-native`), and optional `summary.md` (`--summary`)
- [x] A-004 R4: `--out <file.tar.gz>` saves both to `<state>/gig/exports/<id>/` and writes a valid `.tar.gz`; `--redact` scrubs secrets and marks `redacted: true`; `.lineage.jsonl` propagates `parent` on re-export of an imported chat
- [x] A-005 R5: Export readers normalize real-shaped fixture transcripts for all 7 CLIs (`claude`, `codex`, `pi`, `copilot`, `opencode`, `kimi`, `agy`) with full tool inputs/outputs preserved; exporting `gemini:<uuid>` exits 1
- [x] A-006 R6: `gig chat export render <id>` produces clean Markdown with optional summary, metadata header, turns, and full tool inputs/outputs
- [x] A-007 R7: `gig chat import` supports `native` (same-CLI lossless with `cwd`/ID remap) and `canonical` (cross-CLI with full tool inputs/outputs) for `claude`, `codex`, `pi`, and `copilot`, and every imported `<target>:<new-id>` is immediately locatable via `gig chat path`
- [x] A-008 R8: `gig chat import` falls back to `mode: "prompt"` for CLIs without `chat.import` (`kimi`, `opencode`, `agy`, `gemini`, custom) and when `--mode prompt` is passed, materializing `transcript.md` and writing nothing to the target CLI's store
- [x] A-009 R9: `gig chat export` (`ls`, `show`, `rm`, `render`) and `gig chat import` pass binary CLI tests for human output, `--json` schema-1 envelopes, completions, exit codes (0/1/2), `skill.md` sync, and `docs/demos/chat-export-import.demo`

### Behavioral Correctness

- [x] A-010 R1: Passive commands (`chat path`, `chat ls`, `chat stats`) continue never reading or printing conversation text, and error messages never leak transcript content
- [x] A-011 R7: `gig chat import` always mints a fresh UUID and never overwrites an existing session file or modifies any agent CLI config file

### Scenario Coverage

- [x] A-012 R4: End-to-end cross-machine transfer scenario (`export --out tar.gz` on HOME A → `import tar.gz --cli <target>` on HOME B → `chat path` → re-export verifies `parent` lineage) is exercised by automated tests
- [x] A-013 R7: Cross-CLI round-trip scenarios (e.g., `claude` → `codex`, `codex` → `pi`, `pi` → `copilot`, `copilot` → `claude`) are exercised and verified locatable by `gig chat path`

### Edge Cases & Error Handling

- [x] A-014 R4: Importing a `.tar.gz` with path traversal (`..`), absolute paths, symlinks, digest mismatch, or ID collision with a different digest fails cleanly with exit 1 and leaves `<state>/gig/exports/` uncorrupted
- [x] A-015 R9: Usage errors (missing `--cli`, invalid `--mode`, invalid `--format`, malformed `<cli>:<id>`, invalid export ID on `show`/`rm`/`render`, empty `--summary`) exit 2 without touching stores

### Code Quality

- [x] A-016 Pattern consistency: New code in `src/internal/chats/`, `src/internal/clis/`, `src/internal/render/`, and `src/cmd/gig/` follows surrounding naming, package layering (thin cobra commands, logic in `internal/`), and schema-1 envelope conventions
- [x] A-017 No unnecessary duplication: Shared state-home hardening, atomic write helpers, and ID guards are reused rather than duplicated
- [x] A-018 No god functions: Functions stay focused and modular (avoiding >50-line monoliths without clear reason) and use named constants instead of magic strings/numbers
- [x] A-019 TDD discipline: Tests are written first per Constitution IX and `fab/project/code-quality.md`, and `just test` (including `net/http` link check and skill sync) passes with zero failures

### Security

- [x] A-020 R3: Export store directories are `0700`, files are `0600`, symlinks and foreign-owned state directories are refused, and `--redact` strips credential patterns before writing

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Store snapshots in `<state>/gig/exports/<id>/` separate from `<state>/gig/chats/<cli>/` | Prevents OpenCode's 1-hour locate-export pruning from touching permanent user snapshots | S:90 R:90 A:95 D:95 |
| 2 | Certain | Use `schema: 1` for both `manifest.yaml` and CLI JSON envelopes | Matches gig's versioned-contract convention (Constitution II) | S:90 R:90 A:95 D:95 |
| 3 | Confident | Bound export transcript reads to 64 MiB and `.tar.gz` uncompressed import to 128 MiB | Protects against runaway files and zip-bombs while accommodating long multi-turn sessions (OpenCode locate export already caps at 32 MiB) | S:75 R:90 A:90 D:85 |
| 4 | Confident | When `--redact` is set, scrub credentials in `transcript.jsonl`, `summary.md`, and `native/` files | Ensures a redacted bundle never leaks secrets via its `native/` copy while keeping default exports 100% lossless | S:80 R:90 A:90 D:90 |

4 assumptions (2 certain, 2 confident, 0 tentative).
