# Intake: Chat Stats Effort and Provider-Agnostic Family Context Window

**Change**: 261212-xzxy-chat-stats-effort-and-family-window
**Created**: 2026-12-12

## Origin

> Execute step G1 (`chat-stats-effort-and-family-window`) of the plan at `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-12-pane-run-and-model-rows.md`.

Initiated from a `/fab-discuss` planning session (`26-12-12-pane-run-and-model-rows.md`) covering PANE `run` and `mdl` rows across `gig` (`G1`) and `hexokit` (`H1`). All design decisions in the plan are locked.

## Why

1. **Problem**: HexoKit's new `mdl` PANE row (`✦ <short-model> · <effort>`) needs the active turn's reasoning effort alongside the model name from `gig chat stats <cli>:<id> --json`. Currently `gig chat stats` extracts `model`, `used_tokens`, `capacity_tokens`, `output_tokens`, `tps`, and `observed_at`, but drops the per-turn `effort` / thinking level recorded in agent CLI transcripts. Additionally, `models.DefaultContextWindow(cli, modelID)` gates model-family fallback capacities (`gemini-*`, `claude-*`, `gpt-*`, `kimi-*`) on the specific `cli` name, which returns `nil` (`capacity_tokens: null`) when a multi-provider CLI (`pi`, `opencode`, `copilot`) runs a model like `google-vertex/gemini-4-argon` without a populated model cache.
2. **Consequence of not fixing**: Downstream callers (`hexokit`) cannot display per-turn reasoning effort on the `mdl` register row without parsing CLI transcripts themselves (which would violate `gig` Constitution Principle IV/V/X), and multi-provider CLIs show missing context capacities (`capacity_tokens: null`) until `gig models` has been run to populate the cache.
3. **Why this approach**: Per `gig` Constitution Principles V and X, per-CLI transcript schemas and model metadata belong in `gig`. Extracting `effort` in each `src/internal/chats/stats_*.go` parser and making `DefaultContextWindow` inspect the bare model ID regardless of `cli` keeps all transcript and model-family knowledge in one place while preserving the privacy boundary (only metadata fields are decoded; no conversation text is read or printed).

## What Changes

### 1. `gig chat stats` Schema & Human Output (`src/internal/chats/stats.go`, `src/internal/render/render.go`, `src/cmd/gig/chat.go`)

Add `Effort *string `json:"effort"`` to `chats.Stats` (immediately after `Model *string `json:"model"``) and `Effort string` to the internal `measurement` struct in `src/internal/chats/stats.go`:

```go
type Stats struct {
	Chat           string   `json:"chat"`
	CLI            string   `json:"cli"`
	ID             string   `json:"id"`
	Model          *string  `json:"model"`
	Effort         *string  `json:"effort"`
	UsedTokens     int      `json:"used_tokens"`
	CapacityTokens *int     `json:"capacity_tokens"`
	OutputTokens   *int     `json:"output_tokens"`
	TPS            *float64 `json:"tps"`
	ObservedAt     string   `json:"observed_at"`
}

type measurement struct {
	Model      string
	Effort     string
	Used       int
	Capacity   int
	Output     *int
	TPS        *float64
	ObservedAt time.Time
}
```

In `buildStats`, populate `s.Effort` when `m.Effort != ""`:

```go
if m.Effort != "" {
	s.Effort = ptr(m.Effort)
}
```

In JSON mode (`gig chat stats <cli>:<id> --json`), `result` always includes `"effort"` (a string when known, `null` when unknown):

```json
{
  "schema": 1,
  "result": {
    "chat": "pi:01a26976-af6d-7136-b12e-baf84c35a9cf",
    "cli": "pi",
    "id": "01a26976-af6d-7136-b12e-baf84c35a9cf",
    "model": "google-vertex/gemini-4-argon",
    "effort": "high",
    "used_tokens": 398811,
    "capacity_tokens": 1000000,
    "output_tokens": 87,
    "tps": 10.3,
    "observed_at": "2026-12-12T09:32:45Z"
  },
  "warnings": []
}
```

In `render.ChatStats` (`src/internal/render/render.go`, human output without `--json`), append `effort=<effort>` after `model=<model>` when `s.Effort != nil`:

```go
if s.Model != nil {
	parts = append(parts, "model="+EscapeCell(*s.Model))
}
if s.Effort != nil {
	parts = append(parts, "effort="+EscapeCell(*s.Effort))
}
```

Update the `gig chat stats` command help text in `src/cmd/gig/chat.go` if it enumerates the returned fields.

### 2. Per-CLI `effort` Extraction (`src/internal/chats/stats_*.go`)

1. **`claude` (`src/internal/chats/stats_claude.go`)**:
   - Add `Effort string `json:"effort"`` and `PerTurnEffort string `json:"perTurnEffort"`` to `claudeStatsLine`.
   - On main-chain `type == "assistant"` with usage (`!l.IsSidechain && l.Message.Usage != nil` and `used > 0`): set `effort := l.Effort`; if `effort == ""` fallback to `l.PerTurnEffort`; set `m.Effort = effort`.

2. **`codex` (`src/internal/chats/stats_codex.go`)**:
   - Add `Effort string `json:"effort"`` to `codexPayload`.
   - In `codexScan`, track `effort string` from `l.Type == "turn_context"` (`if p.Effort != "" { s.effort = p.Effort }`) and copy `Effort: s.effort` into `s.m` in `tokenCount`.

3. **`pi` (`src/internal/chats/stats_pi.go`)**:
   - Add top-level `ThinkingLevel string `json:"thinkingLevel"`` (for `type == "thinking_level_change"`) and `Message.ThinkingLevel string `json:"thinkingLevel"`` to `piStatsLine`.
   - Track running `thinkingLevel string` from `l.Type == "thinking_level_change"` records (`if l.ThinkingLevel != "" { thinkingLevel = l.ThinkingLevel }`); on `l.Type == "message"` (`l.Message.Role == "assistant"` with usage), prefer `l.Message.ThinkingLevel` when non-empty, else the tracked `thinkingLevel`, and assign to `m.Effort`.

4. **`kimi` (`src/internal/chats/stats_kimi.go`)**:
   - Add `ThinkingEffort string `json:"thinkingEffort"`` (on `type == "profile.bind"`) to `kimiStatsLine`.
   - Track running `effort string` from `l.Type == "profile.bind"` (`if l.ThinkingEffort != "" { effort = l.ThinkingEffort }`) and assign `Effort: effort` on `usage.record`.

5. **`agy` & `gemini` (`src/internal/chats/stats_gemini.go`)**:
   - In `parseGoogleStats`, for `l.Type == googlePlannerResponse` (`agy`), check if `l.Model` ends with a known effort suffix (`-none`, `-low`, `-medium`, `-high`, `-xhigh`, `-max`): if so, split e.g. `gemini-4-carbon-high` into `Model: "gemini-4-carbon"`, `Effort: "high"`. (Both `gemini-4-carbon` and `gemini-4-carbon-high` still resolve `1000000` in `ContextWindowFor`.)

6. **`opencode` (`src/internal/chats/stats_opencode.go`)**:
   - Add `Variant string `json:"variant"`` to `opencodeBody` and `opencodeBody.Model`.
   - If the resolved model ID contains `#<variant>` (e.g. `provider/model#high`), split at `#` into `Model` and `Effort`; else if a `Variant` field is non-empty (checking message `b.Variant`, `b.Model.Variant`, then session `doc.Info.Variant`, `doc.Info.Model.Variant`), use that `Variant` as `Effort`.

7. **`copilot` (`src/internal/chats/stats_copilot.go`)**:
   - `Effort` remains `""` (`null` in JSON) as Copilot's `session.usage_record` does not log the effort level string.

### 3. Provider-Agnostic `DefaultContextWindow` (`src/internal/models/context_window.go`)

Update `DefaultContextWindow(cli, modelID string) *int` so family matching inspects the bare model ID (after any `<provider>/` prefix, lowercased) across all CLIs regardless of `cli`:

```go
func DefaultContextWindow(cli, modelID string) *int {
	id := strings.ToLower(modelID)
	if i := strings.LastIndex(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	var window int
	switch {
	case id == "opus" || id == "sonnet" || id == "haiku" || strings.HasPrefix(id, "claude-"):
		window = claudeContextWindow
	case strings.HasPrefix(id, "gemini-"):
		window = geminiContextWindow
	case strings.HasPrefix(id, "gpt-"):
		window = gptContextWindow
	case strings.HasPrefix(id, "kimi-"):
		window = kimiContextWindow
	default:
		return nil
	}
	return &window
}
```

### 4. Verification, Demo & Docs

- Update `src/internal/chats/stats_test.go`, `src/cmd/gig/chat_stats_test.go`, `src/internal/render/render_test.go` (if applicable), and `src/internal/models/context_window_test.go`.
- Update `docs/demos/chat-stats.demo` to show `effort` extraction in `gig chat stats` output and run `just demo chat-stats --before`.
- Update `docs/site/skill.md` and sync `src/cmd/gig/skill.md` via `just sync-skill`.
- Hydrate memory in `docs/memory/resolution/chats.md`, `docs/memory/resolution/model-discovery.md`, `docs/memory/cli/json-envelope.md`, and `docs/memory/cli/commands.md`.

## Affected Memory

- `resolution/chats`: (modify) Document `effort` field extraction per CLI in `gig chat stats` (`claude`, `codex`, `pi`, `kimi`, `agy`, `opencode`, `copilot`/`gemini`).
- `resolution/model-discovery`: (modify) Document that `models.DefaultContextWindow` matches model family prefixes on the bare model ID regardless of CLI.
- `cli/json-envelope`: (modify) Add `"effort"` to the `gig chat stats <cli>:<id> --json` result specification.
- `cli/commands`: (modify) Add `[effort=<e>]` to the `gig chat stats` human output line format.

## Impact

- **`src/internal/chats/`**: `stats.go`, `stats_claude.go`, `stats_codex.go`, `stats_pi.go`, `stats_kimi.go`, `stats_gemini.go`, `stats_opencode.go`, `stats_test.go`.
- **`src/internal/render/`**: `render.go` (`ChatStats`).
- **`src/internal/models/`**: `context_window.go`, `context_window_test.go`.
- **`src/cmd/gig/`**: `chat.go`, `chat_stats_test.go`, `skill.md`.
- **`docs/`**: `docs/demos/chat-stats.demo`, `docs/site/skill.md`, `docs/memory/resolution/chats.md`, `docs/memory/resolution/model-discovery.md`, `docs/memory/cli/json-envelope.md`, `docs/memory/cli/commands.md`.

## Open Questions

None — all design choices are locked in the plan (`26-12-12-pane-run-and-model-rows.md`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Add `Effort *string `json:"effort"`` to `chats.Stats` and append `effort=<effort>` after `model=<model>` in `render.ChatStats` | Locked in plan `26-12-12-pane-run-and-model-rows.md` § Worker 1.1 | S:95 R:90 A:95 D:95 |
| 2 | Certain | Extract per-CLI `effort` in `stats_claude.go`, `stats_codex.go`, `stats_pi.go`, `stats_kimi.go`, `stats_gemini.go`, and `stats_opencode.go`, leaving `copilot` and `gemini` nil | Locked in plan `26-12-12-pane-run-and-model-rows.md` § Worker 1.2 | S:95 R:90 A:95 D:95 |
| 3 | Certain | Make `models.DefaultContextWindow(cli, modelID)` match model families (`claude-*`/`opus`/`sonnet`/`haiku`, `gemini-*`, `gpt-*`, `kimi-*`) on the bare model ID regardless of `cli` | Locked in plan `26-12-12-pane-run-and-model-rows.md` § Worker 1.3 | S:95 R:95 A:95 D:95 |

3 assumptions (3 certain, 0 confident, 0 tentative, 0 unresolved).
