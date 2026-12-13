---
type: memory
description: "Locating, listing and measuring agent CLI chats: reader roots and env overrides, layered id guards, bounded header reads, Claude live detection, the Kimi index and tree merge, the Codex rollout filename convention, the pi session and Copilot session-state layouts, chat ls dedupe and limits, the OpenCode sanitized-export lifecycle, and chat stats (per-CLI token and effort extraction, invalidation, tps, capacity resolution)."
---
# Chats

**Domain**: resolution

## Overview

A chat is a conversation an agent CLI keeps. `src/internal/chats` locates one chat's path, lists recent chats and reports the latest turn's context use (`gig chat stats`) without printing, copying or caching conversation content (Constitution X). The one exception is a CLI whose store has no per-chat file: its own sanitizing export writes a private file under gig's state home. A definition's `chat` block selects a built-in reader or an export argv ([agent-cli-definitions](/resolution/agent-cli-definitions.md)); the commands are in [commands](/cli/commands.md) and their JSON in [json-envelope](/cli/json-envelope.md).

## Requirements

### Requirement: Chat reference and id guards
A chat reference SHALL be `<cli>:<id>`, split at the first colon; a missing colon or an empty side is a usage error. Every id SHALL pass these guards before any path or argv is built:

1. the hard code floor `^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$` — no leading dash, nothing path- or glob-bearing, at most 128 bytes;
2. the definition's `chat.id` RE2 grammar;
3. for a file reader, that reader's own ported guard (Claude and Gemini lowercase UUID, Codex, Copilot, agy and pi any-case UUID, Kimi a safe token).

`chats.CheckToken` applies the floor alone, before definitions load; `CheckID` applies the floor and `chat.id`; `CheckLocatorID` adds the reader guard. Resolution calls `CheckLocatorID`, so a widened user definition can narrow but never widen what the reader admits. A definition with no `chat` has no grammar to reject.

### Requirement: File readers
A built-in reader locates one id's file and, where the CLI's store is enumerable, scans candidate files. Each keeps its id guard in front of every path it builds and refuses a non-regular file: `openRegularFile` opens with `O_RDONLY|O_NONBLOCK` and checks the open descriptor, so a FIFO or a directory never blocks. A root honors the CLI's own home variable; a relative override resolves against the process working directory, so returned paths are absolute.

| Reader | Root | Locate | `ls` cwd |
|---|---|---|---|
| `claude` | `$CLAUDE_CONFIG_DIR` else `~/.claude` | `projects/*/<id>.jsonl`, first regular file | first record carrying `cwd` |
| `codex` | `$CODEX_HOME` else `~/.codex` | `sessions/*/*/*/rollout-*-<id>.jsonl` | `payload.cwd` of the first-line `session_meta` record |
| `copilot` | `$COPILOT_HOME` else `~/.copilot` | `session-state/<id>/events.jsonl`, a regular file | `cwd` line of the sibling `workspace.yaml`, else `data.context.cwd` of the `session.start` event |
| `gemini` | `~/.gemini` | `tmp/*/chats/session-*-<id[:8]>.jsonl`, confirmed by the full `sessionId` in the first record | null |
| `kimi` | `$KIMI_CODE_HOME` else `~/.kimi-code` | an index record's `sessionDir`, then the `agents/main/wire.jsonl` tree | the index record's `workDir` |
| `pi` | `$PI_CODING_AGENT_SESSION_DIR`, else `$PI_CODING_AGENT_DIR/sessions`, else `~/.pi/agent/sessions` | `<root>/*/<timestamp>_<id>.jsonl`, confirmed by the first line | `cwd` of the first-line `type: "session"` header |
| `agy` | `~/.gemini/antigravity-cli/brain` | `<lower id>/.system_generated/logs/transcript.jsonl` | null |

Claude's `--cwd` filter narrows the scan to `projects/<slug(cwd)>/`, where the slug replaces every byte outside `[A-Za-z0-9]` with `-`; the row's own `cwd` disambiguates a slug collision.

A header read parses only `sessionId`/`id`/`session_id` and `cwd` from at most the first 1 MiB; an unreadable file yields no row. Nothing else read is printed, logged or written.

#### Kimi index and tree
Kimi's `session_index.jsonl` holds `{sessionId, sessionDir, workDir}` records, read bounded to 1 MiB. A record's `sessionDir` counts only when it is clean and strictly under `<root>/sessions/`; a relative directory resolves against the process working directory before the containment check, so the two are compared in one coordinate system. The index is read first — its `sessionId` is authoritative and it carries `workDir` — then the `sessions/*/<id>/agents/main/wire.jsonl` tree, keyed by directory name. Both guards run on a known id or directory name before a path under it is built, and repeated paths are dropped. Locate tries each matching index record in turn, so a stale record whose directory is gone does not hide a later readable one.

#### Codex filename convention
A Codex rollout is `rollout-<timestamp>-<uuid>.jsonl` under `sessions/YYYY/MM/DD/`. The `rollout-` prefix and `.jsonl` extension are literal lowercase; the UUID is matched case-insensitively against the reference, but the guards apply to the UUID as spelled in the filename. Scan and locate share this one convention, so a filename spelling the definition excludes is skipped before it is stat'ed or opened.

#### Copilot session layout
A Copilot session is a directory `session-state/<uuid>/` holding `events.jsonl` (the transcript) and `workspace.yaml` (flat `key: value` text). The directory name is the id; it must be a UUID (any case) passing the floor, the reader's grammar and the definition's `chat.id` before any path under it is built, and a session without a regular `events.jsonl` is not a chat. The cwd read keeps only the `cwd:` line of `workspace.yaml` (bounded to 1 MiB) and falls back to the first `session.start` event's `context.cwd`; nothing else is kept. `live` is `null`.

#### pi session layout
A pi session is `<timestamp>_<id>.jsonl` in a directory named `--<cwd with separators replaced>--` under pi's default session store. That directory name is lossy, so the cwd is never decoded from it: it comes from the file's first line, a `{"type":"session","id":…,"cwd":…}` header, which is the only line read (bounded to 1 MiB). The id in the filename must be a UUID (any case) that passes the floor, the reader's grammar and the definition's `chat.id` before a path is built; the first `_` ends the timestamp. A file is the chat only when its header is a `type: "session"` record whose `id` equals the filename's id case-insensitively. A file whose first line is another record type, or whose header id differs from the filename, is not located and yields no `ls` row. `live` is `null`: pi keeps no per-process session file.

The reader scans exactly one level below the root (`<root>/*/*.jsonl`). That is pi's layout under the default store. When `PI_CODING_AGENT_SESSION_DIR` is set, pi writes its session files directly in that directory, with no `--<path>--` level, so the reader finds none of them there; `PI_CODING_AGENT_DIR` moves the default store and is followed correctly. pi's `--session-dir` flag and `settings.json` `sessionDir` are not read. A custom `--session-id` that is not a UUID is not a chat gig locates.

### Requirement: Claude live detection
For `chat.live: {reader: claude}`, each `<root>/sessions/*.json` SHALL be read boundedly for `pid` and `sessionId`. A chat is live when a file names it and the pid is alive: `kill(pid, 0)` succeeds or fails with `EPERM`. A file with a dead pid marks the chat not live; a chat with no session file is not live. Every row for a CLI without `chat.live` reports `live: null`.

### Requirement: OpenCode sanitized export
A CLI whose store has no per-chat file (`chat.locate: {export: argv}`) has its own export command write the chat into a private file, which gig returns as `kind: export`. gig substitutes `{id}` into the argv and runs it directly, with no shell, discarding stderr:

- The binary is looked up on `PATH`; a miss is exit 1 naming it.
- The exporter's whole budget is 15 s. An exporter that finishes inside it succeeds; at the deadline gig kills the exporter's process group and closes the read end at that same deadline, so no pipe drain outlives it.
- stdout is captured to a 32 MiB bound; over the bound is an error and no file is written. A non-zero exit or empty stdout is not found.

The destination is `<state home>/gig/chats/<cli>/`, where `<state home>` is an absolute `$XDG_STATE_HOME` else `~/.local/state`. Each component is created `0700`; an existing component must be a real directory owned by the current uid, otherwise the export is refused (a symlink or a foreign owner), and owner permissions are tightened to `0700`. Under an exclusive `flock` on `.lock` — opened `O_NOFOLLOW` and verified as an owned regular file before locking, because gig has no daemon to serialize from memory (Constitution I) — artifacts past the one-hour grace are pruned and the in-grace count is checked against a cap of 16. At the cap the export is refused rather than evicting a path already handed out. The data is written to a `CreateTemp` sibling (`.export-*`, `0600`) and atomically renamed onto `<id>.json`. A later export prunes artifacts past the hour.

### Requirement: Listing chats
`gig chat ls` SHALL scan every listable definition and return rows newest-first by file modification time. A chat reference (`cli:id`) yields one row however many sources name it — repeated Kimi index records, two paths to one wire file, two Codex rollouts with one session id — because candidates are deduplicated before the limit and the truncation notice count; the newest row wins. Both id guards apply to every emitted row. A missing root is zero rows; an unreadable file is skipped. Work is bounded: files are stat'ed and sorted, and header reads happen newest-first.

#### Scenario: Duplicate sources
- **GIVEN** a Kimi index naming one session twice and two Codex rollouts with one session id
- **WHEN** `gig chat ls --limit 1 --json` runs
- **THEN** each chat appears once and the repeats do not cause a truncation notice

### Requirement: Chat statistics
`chats.ReadStats(def, id, capacity)` SHALL locate a chat as `Locate` does, read a bounded tail of it and return the latest valid current-window measurement. A file chat is read from its last 2 MiB; a cut that falls inside a line drops that partial line, and a cut on a line boundary keeps the line. An exported chat (OpenCode) is read whole. Parsers are keyed by the definition's `chat.locate.reader`, or by export, and each decodes only numeric token fields, the model id, the effort level and timestamps; a line that is not JSON is skipped. A transcript with no valid measurement, or one invalidated since its last measurement, yields `ErrNoMeasurement` (exit 1). The result is `{chat, cli, id, model, effort, used_tokens, capacity_tokens, capacity_source, output_tokens, tps, observed_at}`; `used_tokens` is the latest request's window, never a session total, and the fields `model`, `effort`, `capacity_tokens`, `capacity_source`, `output_tokens` and `tps` are null when unknown. `observed_at` is the record's UTC time; a transcript with no usable timestamp is dated by its file's modification time.

| CLI | Source record | `effort` | `used_tokens` | `output_tokens` | `tps` | Invalidated by |
|---|---|---|---|---|---|---|
| `claude` | latest non-sidechain `assistant` with `message.usage` | `effort`, else `perTurnEffort` | `input + cache_read + cache_creation + output` | `output` | null | a `summary` record or a `system`/`compact_boundary` record |
| `codex` | latest `event_msg` `token_count`; model and effort from the latest `turn_context` | `turn_context` `effort` | `last_token_usage.total_tokens` | `output_tokens + reasoning_output_tokens` | null | a `turn_context` model switch, an `event_msg` of `turn_started`, `task_started`, `context_compacted` or `thread_rolled_back`, or a `compacted` record, after the last `token_count` |
| `pi` | latest `message` with `role: assistant` and `usage` | `message.thinkingLevel`, else latest `thinking_level_change` `thinkingLevel` | `totalTokens`, else `input + cacheRead + cacheWrite + output` | `output` (pi's reasoning count sits inside it) | `output / (durationMs/1000)` when both are positive | a `compaction` or `model_change` record |
| `kimi` | latest turn-scope `usage.record` | `thinkingEffort` from the latest `profile.bind` | `inputOther + inputCacheRead + inputCacheCreation + output`, replaced by a later `token_counting.turn_recorded`/`measured` `tokens > 0` (which also takes its time) | `output` | `output` over the time since the latest `turn.prompt` or `tools.settled` | — |
| `copilot` | latest `session.usage_record` | null | `inputTokens + outputTokens` | `outputTokens + reasoningTokens` | `output` over `duration` less `timeToFirstTokenMs` when that is positive and shorter, else over `duration` | — |
| `agy` | latest `PLANNER_RESPONSE` | trailing `-<level>` (`none, low, medium, high, xhigh, max`) split from `model`, else null | `input_tokens + cache_read_tokens + output_tokens` | `output_tokens` | null | — |
| `gemini` | latest `type: gemini` record with `tokens` | null | `tokens.total`, else `input + output + thoughts + tool` | `output + thoughts` | null | — |
| `opencode` | latest assistant message with `tokens` in the export | `#<variant>` split from the resolved model id, else message or session `variant` | `input + cache.read + cache.write + output + reasoning` | `output + reasoning` | `output` over first token (else creation) to completion | — |

`codex` capacity is the `token_count`'s `model_context_window` and `copilot` capacity is `maxPromptTokens`; both are used when positive. A codex `token_count` whose cumulative `total_token_usage.total_tokens` equals the accepted one is a replay: it neither refreshes `observed_at` nor revives an invalidated reading. A `usage.record` with a non-turn `usageScope`, a record with no counted tokens and a claude sidechain or `<synthetic>` model never become a measurement (a synthetic model with real usage reads as no model). pi qualifies a bare model with its provider (`provider/model`); opencode uses `providerID/id`, and an `auto` model id reads as the session's own `info.model.id`, else no model. `tps` is set only from timing the transcript records, rounded to one decimal, and only for positive output and elapsed time.

The `capacity_source` field identifies a transcript measurement (`reported`), an exact model capacity (`catalog`), or a predecessor or line default (`inferred`). Capacity resolves in order: the transcript's own, then the `capacity` function the caller passes for the measured model, else null. The `gig chat stats` command passes the models package's `ContextWindowFor` ([model-discovery](/resolution/model-discovery.md)); `internal/chats` does not import the models package.

#### Scenario: Compaction after the last turn
- **GIVEN** a Claude chat whose last record is a `compact_boundary` after its newest assistant turn
- **WHEN** `gig chat stats claude:<id>` runs
- **THEN** it exits 1 with no output on stdout

### Requirement: Principle X boundary
gig SHALL locate chats and MUST NOT print, copy or cache their content. A reader may read as much of a chat file as it needs to confirm the id, the directory the chat belongs to, and the latest turn's token, model, effort and timing statistics. The one exception is the OpenCode sanitized export above, whose private file lives under gig's state home and is removed by a later export once it is past an hour. No transcript text from a file reader reaches stdout, stderr or the state home, and a stats error never echoes transcript content.

## Design Decisions

### A CLI's own sanitized export stands in for reading
**Decision**: Where a CLI keeps chats in a store with no per-chat file, gig runs the CLI's own `session export --sanitize` into a private file under its state home and returns the path.
**Why**: A path is all a caller needs, and the CLI's own sanitizer strips secrets the way its author intends (Constitution VII); Constitution X carries this narrow exception.
**Rejected**: Reading the CLI's own store directly, which would make gig own the redaction; returning the export argv to the caller, which would have to run it itself.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### The pi reader trusts the header, not the directory name
**Decision**: The pi reader takes a session's id and cwd from the first-line header and uses the filename only to pick candidates.
**Why**: The `--<path>--` directory name replaces `/`, `\` and `:` with `-`, so it cannot be decoded back to a cwd; the header is the one place pi records the directory, and reading only that line stays within Constitution X.
**Rejected**: Decoding the cwd from the directory name, which mislabels any path containing a dash; reading further into the file, which would read conversation content.
*Introduced by*: 261211-d39m-ship-pi-agent-cli

### Id guards layer before any path
**Decision**: The hard code floor, the definition's `chat.id` and the reader's own grammar all run before a path or argv is built; a user definition can narrow what the reader admits but never widen it.
**Why**: Chat ids reach paths and argv, so a user override must not turn a data file into a traversal, and the reader keeps the guard hexokit established.
**Rejected**: Trusting the definition alone, which lets a widened override reach the filesystem; trusting the reader alone, which leaves no grammar for CLIs without a reader.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### Export serialization is a file lock
**Decision**: Concurrent exports serialize prune-check-write with an exclusive `flock` on `<dir>/.lock`.
**Why**: gig keeps no state between invocations (Constitution I), so an in-process mutex does not span processes.
**Rejected**: Relying on rename atomicity alone, because two exporters could both pass the cap check.
*Introduced by*: 261205-xj3j-agent-cli-chats-resume-fork

### Stats parsers are per-CLI functions over a bounded tail
**Decision**: Each CLI has one small parser function in `src/internal/chats/stats_*.go`, selected by the definition's `chat.locate.reader` (export for OpenCode), returning one measurement that `ReadStats` completes with capacity.
**Why**: Constitution V keeps CLI facts in definitions and readers, transcript schemas differ too much for one generic walker, and a bounded tail keeps the read cheap while holding the latest turn.
**Rejected**: A single generic JSON walker, which would not stay readable across eight schemas; reading the whole transcript, which is unbounded.
*Introduced by*: 261212-1o3y-chat-stats-model-context-window

### pi reasoning is not added to output
**Decision**: pi's output count is `usage.output` alone.
**Why**: Real pi transcripts show `totalTokens` equals input, cache and output tokens with `reasoning` already inside `output`, so adding it double counts.
**Rejected**: `output + reasoning`, which overstates output by the reasoning count.
*Introduced by*: 261212-1o3y-chat-stats-model-context-window
