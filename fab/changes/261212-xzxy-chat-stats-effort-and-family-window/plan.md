# Plan: Chat Stats Effort and Provider-Agnostic Family Context Window

**Change**: 261212-xzxy-chat-stats-effort-and-family-window
**Intake**: `intake.md`

## Requirements

### Resolution: Provider-Agnostic Family Context Window

#### R1: CLI-Agnostic `DefaultContextWindow`
`models.DefaultContextWindow(cli, modelID string) *int` SHALL resolve the built-in family context window capacity from the bare model ID (lowercased, after any `<provider>/` prefix) regardless of the `cli` argument:
- `id == "opus" || id == "sonnet" || id == "haiku" || strings.HasPrefix(id, "claude-")` → `200000`
- `strings.HasPrefix(id, "gemini-")` → `1000000`
- `strings.HasPrefix(id, "gpt-")` → `258400`
- `strings.HasPrefix(id, "kimi-")` → `262144`
- Any other model ID → `nil`

- **GIVEN** a multi-provider CLI such as `pi`, `opencode`, or `copilot` with no cached model entry
- **WHEN** `models.DefaultContextWindow("pi", "google-vertex/gemini-4-argon")` or `models.ContextWindowFor(piDef, "google-vertex/gemini-4-argon")` is called
- **THEN** it returns `1000000`
- **AND** `DefaultContextWindow("opencode", "anthropic/claude-opus-4-6")` returns `200000`, `DefaultContextWindow("pi", "openai/gpt-6.2-sol")` returns `258400`, and `DefaultContextWindow("opencode", "moonshot/kimi-k3")` returns `262144`

### Resolution: Per-CLI `effort` Extraction in `chats.ReadStats`

#### R2: `chats.Stats` `Effort` Field and Per-CLI Transcript Extraction
`chats.Stats` SHALL include `Effort *string `json:"effort"`` (populated when the parser extracts a non-empty `Effort` on `measurement`, otherwise `nil`). Each CLI transcript parser SHALL extract `Effort` as follows:
1. **`claude` (`stats_claude.go`)**: On a main-chain `type == "assistant"` record with usage (`!l.IsSidechain && l.Message.Usage != nil` and `used > 0`), set `Effort` to top-level `effort` if non-empty, else top-level `perTurnEffort`.
2. **`codex` (`stats_codex.go`)**: Track `effort` from `type == "turn_context"` payload (`if p.Effort != "" { s.effort = p.Effort }`) and copy `Effort: s.effort` into the measurement on `token_count`.
3. **`pi` (`stats_pi.go`)**: Track running `thinkingLevel` from `type == "thinking_level_change"` records (`if l.ThinkingLevel != "" { thinkingLevel = l.ThinkingLevel }`); on `type == "message"` (`role == "assistant"` with usage), set `Effort` to `l.Message.ThinkingLevel` when non-empty, else the tracked `thinkingLevel`.
4. **`kimi` (`stats_kimi.go`)**: Track running `effort` from `type == "profile.bind"` `thinkingEffort` (`if l.ThinkingEffort != "" { effort = l.ThinkingEffort }`) and assign `Effort: effort` on `usage.record`.
5. **`agy` & `gemini` (`stats_gemini.go`)**: On `l.Type == "PLANNER_RESPONSE"` (`agy`), if `l.Model` ends with a known effort suffix (`-none`, `-low`, `-medium`, `-high`, `-xhigh`, `-max`) after a non-empty family prefix, split `l.Model` into `Model: <family>` and `Effort: <level>`. `gemini` records leave `Effort` empty.
6. **`opencode` (`stats_opencode.go`)**: If the resolved model ID (`opencodeModel(b, doc.Info)`) contains `#<variant>` with a non-empty base model, split at `#` into `Model` and `Effort`; otherwise if a `variant` field is non-empty on the message or session model (`b.Variant`, `b.Model.Variant`, `doc.Info.Variant`, `doc.Info.Model.Variant`), set `Effort` to that `variant`.
7. **`copilot` (`stats_copilot.go`)**: Leave `Effort` empty (`nil` in `Stats`).

- **GIVEN** transcripts for `claude`, `codex`, `pi`, `kimi`, `agy`, and `opencode` carrying per-turn effort metadata
- **WHEN** `chats.ReadStats` parses each transcript
- **THEN** `Stats.Effort` equals the extracted effort string, and for `agy` a suffixed model such as `gemini-4-carbon-high` splits into `Model: "gemini-4-carbon"` and `Effort: "high"`
- **AND** when a transcript carries no effort (such as `copilot`, `gemini`, or a turn without effort metadata), `Stats.Effort` is `nil`

### CLI: `gig chat stats` JSON Envelope, Human Output, and Docs

#### R3: `gig chat stats` JSON and Human Output
`gig chat stats <cli>:<id> --json` SHALL always emit `"effort"` in `result` (string when known, `null` when unknown). Without `--json`, `render.ChatStats` SHALL append `effort=<effort>` (escaped via `EscapeCell`) immediately after `model=<model>` when `Effort != nil`:
`<chat>  <used>[/<capacity> (<pct>%)]  [out=<n>]  [model=<m>]  [effort=<e>]  [tps=<tps>]  <observed_at>`.
The command help text, `docs/site/skill.md` (synced to `src/cmd/gig/skill.md`), and `docs/demos/chat-stats.demo` SHALL reflect the `effort` field.

- **GIVEN** a chat whose latest turn has `model = "google-vertex/gemini-4-argon"` and `effort = "high"`
- **WHEN** `gig chat stats <cli>:<id>` runs in human mode and with `--json`
- **THEN** human mode prints `effort=high` immediately after `model=google-vertex/gemini-4-argon`
- **AND** `--json` mode includes `"effort": "high"` in `result` (or `"effort": null` when unknown)

### Design Decisions

#### Family context windows match on bare model ID across all CLIs
**Decision**: `models.DefaultContextWindow(cli, modelID)` matches `claude-*`/`opus`/`sonnet`/`haiku`, `gemini-*`, `gpt-*`, and `kimi-*` on the lowercased bare model ID after any `<provider>/` prefix without restricting to a specific `cli`.
**Why**: Multi-provider CLIs (`pi`, `opencode`, `copilot`) run models from multiple families (e.g. `google-vertex/gemini-4-argon` on `pi`) and need a fallback capacity before `gig models` populates the model cache.
**Rejected**: Gating each family on a fixed list of CLIs, which leaves `capacity_tokens: null` whenever a multi-provider CLI uses a model family without a cached discovery entry.
*Introduced by*: 261212-xzxy-chat-stats-effort-and-family-window

## Tasks

### Phase 1: Setup & Model Family Context Window

- [x] T001 Write failing unit tests in `src/internal/models/context_window_test.go` for CLI-agnostic family matching, then update `DefaultContextWindow` in `src/internal/models/context_window.go` to match model families on the bare model ID regardless of `cli` <!-- R1 -->

### Phase 2: Core Implementation — Per-CLI `effort` Extraction

- [x] T002 Write failing unit tests in `src/internal/chats/stats_test.go` for per-CLI `effort` extraction across `claude`, `codex`, `pi`, `kimi`, `agy`, `gemini`, `opencode`, and `copilot`, then add `Effort` to `Stats` and `measurement` in `src/internal/chats/stats.go` and implement extraction in `src/internal/chats/stats_claude.go`, `src/internal/chats/stats_codex.go`, `src/internal/chats/stats_pi.go`, `src/internal/chats/stats_kimi.go`, `src/internal/chats/stats_gemini.go`, and `src/internal/chats/stats_opencode.go` <!-- R2 -->

### Phase 3: Integration — Human Rendering & Binary Tests

- [x] T003 Write failing tests in `src/cmd/gig/chat_stats_test.go` for `effort` in `--json` and human output (and CLI-agnostic capacity fallback), then update `render.ChatStats` in `src/internal/render/render.go` and `chatStatsCmd` help in `src/cmd/gig/chat.go` <!-- R3 -->

### Phase 4: Polish — Demo & Skill Bundle

- [x] T004 Update `docs/demos/chat-stats.demo` and `docs/site/skill.md`, and sync `src/cmd/gig/skill.md` via `just sync-skill` <!-- R3 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `models.DefaultContextWindow` resolves `200000` for `opus`/`sonnet`/`haiku`/`claude-*`, `1000000` for `gemini-*`, `258400` for `gpt-*`, and `262144` for `kimi-*` on the bare model ID regardless of `cli`
- [x] A-002 R2: `chats.Stats` carries `Effort *string `json:"effort"`` and `parseClaudeStats`, `parseCodexStats`, `parsePiStats`, `parseKimiStats`, `parseGoogleStats`, and `parseOpencodeStats` extract per-turn `Effort` as specified
- [x] A-003 R3: `render.ChatStats` appends `effort=<effort>` after `model=<model>` when `Effort != nil`, and `docs/site/skill.md`, `src/cmd/gig/skill.md`, and `docs/demos/chat-stats.demo` are updated

### Behavioral Correctness

- [x] A-004 R1: Multi-provider CLIs (`pi`, `opencode`, `copilot`) resolve family fallback capacities via `models.ContextWindowFor` when the model cache has no entry for the model
- [x] A-005 R2: `agy` `PLANNER_RESPONSE` model IDs ending in `-none`, `-low`, `-medium`, `-high`, `-xhigh`, or `-max` split into base `Model` and `Effort`, while still resolving `1000000` capacity

### Scenario Coverage

- [x] A-006 R2: Unit tests in `src/internal/chats/stats_test.go` verify `Effort` extraction and fallback rules for `claude` (`effort` and `perTurnEffort`), `codex` (`turn_context.effort`), `pi` (`thinking_level_change` and `message.thinkingLevel`), `kimi` (`profile.bind.thinkingEffort`), `agy` (effort suffix split), and `opencode` (`#variant` and `variant` field)
- [x] A-007 R3: Binary tests in `src/cmd/gig/chat_stats_test.go` verify `"effort"` in `--json` output (both string and `null`) and `effort=<effort>` in human output

### Edge Cases & Error Handling

- [x] A-008 R2: Transcripts without effort metadata (`copilot`, `gemini`, or turns omitting effort fields) yield `Effort == nil` (`"effort": null` in JSON) and omit `effort=` from human output

### Code Quality

- [x] A-009 Pattern consistency: New code follows naming and structural patterns of surrounding code in `src/internal/chats/`, `src/internal/models/`, and `src/internal/render/`
- [x] A-010 No unnecessary duplication: Existing utilities (`EscapeCell`, `ptr`, slice/string helpers) are reused where applicable
- [x] A-011 Readability and maintainability: Parser logic remains clear and concise over cleverness
- [x] A-012 No god functions: No added or modified function exceeds 50 lines without clear reason
- [x] A-013 No magic strings or numbers: Effort suffix lists and context window capacities use named constants or variables

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | In `stats_opencode.go`, check `#<variant>` suffix on the resolved model ID first, then fall back to `b.Variant`, `b.Model.Variant`, `doc.Info.Variant`, and `doc.Info.Model.Variant` | Matches plan § Worker 1.2 item 6 (`Variant` on `opencodeBody` / `opencodeBody.Model` and `#<variant>` split) | S:95 R:95 A:95 D:95 |
| 2 | Certain | Keep `cli` parameter in `models.DefaultContextWindow(cli, modelID string) *int` signature for caller compatibility while matching purely on bare `modelID` | Plan § Worker 1.3 specifies `Update DefaultContextWindow(cli, modelID string) *int so family matching inspects the bare model ID (after any <provider>/ prefix) across all CLIs` | S:95 R:95 A:95 D:95 |

2 assumptions (2 certain, 0 confident, 0 tentative).
