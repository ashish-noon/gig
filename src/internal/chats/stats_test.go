package chats

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const statsMarker = "ZZCHATSECRETZZ"

// jl renders records as JSONL, each carrying the secret marker as content that
// no parser may ever surface.
func jl(t *testing.T, records ...map[string]any) []byte {
	t.Helper()
	var b strings.Builder
	for _, rec := range records {
		rec["content"] = statsMarker
		out, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(out)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

type obj = map[string]any

func mustParse(t *testing.T, reader string, data []byte) measurement {
	t.Helper()
	m, err := parseStats(reader, data)
	if err != nil {
		t.Fatalf("parseStats(%s): %v", reader, err)
	}
	return m
}

func wantNone(t *testing.T, reader string, data []byte) {
	t.Helper()
	if _, err := parseStats(reader, data); !errors.Is(err, ErrNoMeasurement) {
		t.Fatalf("parseStats(%s) error = %v, want ErrNoMeasurement", reader, err)
	}
}

func at(s string) time.Time {
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return ts
}

func eqInt(t *testing.T, label string, got *int, want int) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s = %v, want %d", label, got, want)
	}
}

func eqTPS(t *testing.T, got *float64, want float64) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("tps = %v, want %v", got, want)
	}
}

func TestRound1(t *testing.T) {
	for in, want := range map[float64]float64{24.96: 25, 8.74: 8.7, 8.75: 8.8, 0.04: 0, 100: 100} {
		if got := round1(in); got != want {
			t.Errorf("round1(%v) = %v, want %v", in, got, want)
		}
	}
}

// --- codex ---

func codexTokenCount(ts string, lastTotal, out, reasoning, cumulative, window int) obj {
	info := obj{
		"last_token_usage":  obj{"total_tokens": lastTotal, "output_tokens": out, "reasoning_output_tokens": reasoning},
		"total_token_usage": obj{"total_tokens": cumulative},
	}
	if window > 0 {
		info["model_context_window"] = window
	}
	return obj{"timestamp": ts, "type": "event_msg", "payload": obj{"type": "token_count", "info": info}}
}

func codexTurn(model string) obj {
	return obj{"type": "turn_context", "payload": obj{"model": model}}
}

func codexEvent(kind string) obj {
	return obj{"type": "event_msg", "payload": obj{"type": kind}}
}

func TestParseCodex(t *testing.T) {
	turn := codexTurn("gpt-6.2-sol")
	turn["payload"].(obj)["effort"] = "xhigh"
	m := mustParse(t, "codex", jl(t,
		obj{"type": "session_meta", "payload": obj{"id": "x"}},
		turn,
		codexTokenCount("2026-12-12T05:00:00Z", 20235, 52, 8, 20235, 258400),
	))
	if m.Used != 20235 || m.Capacity != 258400 || m.Model != "gpt-6.2-sol" || m.Effort != "xhigh" || m.TPS != nil {
		t.Errorf("measurement = %+v", m)
	}
	eqInt(t, "output", m.Output, 60)
	if !m.ObservedAt.Equal(at("2026-12-12T05:00:00Z")) {
		t.Errorf("observed = %v", m.ObservedAt)
	}
}

func TestParseCodexLatestAndDuplicateDoesNotRefresh(t *testing.T) {
	m := mustParse(t, "codex", jl(t,
		codexTurn("m"),
		codexTokenCount("2026-12-12T05:00:00Z", 100, 5, 0, 100, 1000),
		codexTokenCount("2026-12-12T05:01:00Z", 150, 7, 0, 250, 1000),
		// A replayed event: the cumulative total did not advance.
		codexTokenCount("2026-12-12T05:09:00Z", 150, 7, 0, 250, 1000),
	))
	if m.Used != 150 || !m.ObservedAt.Equal(at("2026-12-12T05:01:00Z")) {
		t.Errorf("measurement = %+v, want the 05:01 reading kept", m)
	}
}

func TestParseCodexInvalidation(t *testing.T) {
	base := func(extra ...obj) []byte {
		recs := []obj{codexTurn("m1"), codexTokenCount("2026-12-12T05:00:00Z", 100, 5, 0, 100, 1000)}
		return jl(t, append(recs, extra...)...)
	}
	for _, tc := range []struct {
		name  string
		extra []obj
	}{
		{"model switch", []obj{codexTurn("m2")}},
		{"task_started", []obj{codexEvent("task_started")}},
		{"turn_started", []obj{codexEvent("turn_started")}},
		{"context_compacted", []obj{codexEvent("context_compacted")}},
		{"thread_rolled_back", []obj{codexEvent("thread_rolled_back")}},
		{"compacted record", []obj{{"type": "compacted", "payload": obj{}}}},
		{"replayed token_count stays invalid", []obj{codexEvent("context_compacted"),
			codexTokenCount("2026-12-12T05:02:00Z", 100, 5, 0, 100, 1000)}},
	} {
		t.Run(tc.name, func(t *testing.T) { wantNone(t, "codex", base(tc.extra...)) })
	}
	// The same model on a later turn does not invalidate, and an advanced
	// cumulative total after an invalidation revives the reading.
	m := mustParse(t, "codex", base(codexEvent("task_started"), codexTurn("m1"),
		codexTokenCount("2026-12-12T05:03:00Z", 220, 9, 1, 320, 1000)))
	if m.Used != 220 || !m.ObservedAt.Equal(at("2026-12-12T05:03:00Z")) {
		t.Errorf("revived measurement = %+v", m)
	}
}

func TestParseCodexNoTokenCountOrNoCapacity(t *testing.T) {
	wantNone(t, "codex", jl(t, codexTurn("m")))
	m := mustParse(t, "codex", jl(t, codexTurn("m"), codexTokenCount("2026-12-12T05:00:00Z", 10, 1, 0, 10, 0)))
	if m.Capacity != 0 {
		t.Errorf("capacity = %d, want 0 (unknown)", m.Capacity)
	}
	wantNone(t, "codex", jl(t, codexTurn("m"), codexTokenCount("2026-12-12T05:00:00Z", 0, 0, 0, 0, 100)))
}

// --- claude ---

func claudeAssistant(ts, model string, sidechain bool, in, cacheRead, cacheCreate, out int) obj {
	return obj{
		"type": "assistant", "timestamp": ts, "isSidechain": sidechain,
		"message": obj{"model": model, "usage": obj{
			"input_tokens": in, "cache_read_input_tokens": cacheRead,
			"cache_creation_input_tokens": cacheCreate, "output_tokens": out}},
	}
}

func TestParseClaude(t *testing.T) {
	rec := claudeAssistant("2026-12-12T05:00:00.250Z", "claude-opus-4-5", false, 2, 28101, 12435, 99)
	rec["effort"] = "high"
	m := mustParse(t, "claude", jl(t, rec))
	if m.Used != 2+28101+12435+99 || m.Model != "claude-opus-4-5" || m.Effort != "high" || m.Capacity != 0 || m.TPS != nil {
		t.Errorf("measurement = %+v", m)
	}
	eqInt(t, "output", m.Output, 99)
	if m.ObservedAt.Unix() != at("2026-12-12T05:00:00Z").Unix() {
		t.Errorf("observed = %v", m.ObservedAt)
	}
	// perTurnEffort is used when effort is absent.
	rec2 := claudeAssistant("2026-12-12T05:00:00Z", "claude-opus-4-5", false, 10, 0, 0, 5)
	rec2["perTurnEffort"] = "medium"
	if got := mustParse(t, "claude", jl(t, rec2)).Effort; got != "medium" {
		t.Errorf("perTurnEffort fallback = %q, want medium", got)
	}
}

func TestParseClaudeSkipsSidechainSyntheticAndEmpty(t *testing.T) {
	m := mustParse(t, "claude", jl(t,
		claudeAssistant("2026-12-12T05:00:00Z", "claude-opus-4-5", false, 10, 0, 0, 5),
		claudeAssistant("2026-12-12T05:01:00Z", "claude-haiku", true, 999, 0, 0, 9),                 // sidechain
		claudeAssistant("2026-12-12T05:02:00Z", "<synthetic>", false, 0, 0, 0, 0),                   // no usage worth reading
		obj{"type": "assistant", "timestamp": "2026-12-12T05:03:00Z", "message": obj{"model": "m"}}, // no usage
	))
	if m.Used != 15 || m.Model != "claude-opus-4-5" {
		t.Errorf("measurement = %+v, want the main-chain 05:00 turn", m)
	}
	// A synthetic model with real usage reads as no model.
	m = mustParse(t, "claude", jl(t, claudeAssistant("2026-12-12T05:00:00Z", "<synthetic>", false, 10, 0, 0, 5)))
	if m.Model != "" || m.Used != 15 {
		t.Errorf("synthetic measurement = %+v", m)
	}
}

func TestParseClaudeCompactionInvalidates(t *testing.T) {
	turn := claudeAssistant("2026-12-12T05:00:00Z", "m", false, 10, 0, 0, 5)
	wantNone(t, "claude", jl(t, turn, obj{"type": "summary"}))
	wantNone(t, "claude", jl(t, turn, obj{"type": "system", "subtype": "compact_boundary"}))
	m := mustParse(t, "claude", jl(t, turn, obj{"type": "system", "subtype": "compact_boundary"},
		claudeAssistant("2026-12-12T05:05:00Z", "m", false, 3, 0, 0, 2)))
	if m.Used != 5 {
		t.Errorf("post-compaction measurement = %+v", m)
	}
	// Another system subtype is not a boundary.
	mustParse(t, "claude", jl(t, turn, obj{"type": "system", "subtype": "informational"}))
	wantNone(t, "claude", jl(t, obj{"type": "user"}))
}

// --- pi ---

func piAssistant(ts, provider, model string, usage obj) obj {
	msg := obj{"role": "assistant", "usage": usage}
	if provider != "" {
		msg["provider"] = provider
	}
	if model != "" {
		msg["model"] = model
	}
	return obj{"type": "message", "timestamp": ts, "message": msg}
}

func TestParsePi(t *testing.T) {
	m := mustParse(t, "pi", jl(t,
		obj{"type": "thinking_level_change", "thinkingLevel": "high"},
		piAssistant("2026-12-12T05:07:46.123Z", "google-vertex", "gemini-3-flash-preview",
			obj{"input": 5954, "output": 104, "cacheRead": 0, "cacheWrite": 0, "reasoning": 47, "totalTokens": 6058})))
	if m.Used != 6058 || m.Model != "google-vertex/gemini-3-flash-preview" || m.Effort != "high" || m.Capacity != 0 {
		t.Errorf("measurement = %+v", m)
	}
	eqInt(t, "output (reasoning is already inside output)", m.Output, 104)
	if m.TPS != nil {
		t.Errorf("tps = %v, want nil without durationMs", *m.TPS)
	}
	// message.thinkingLevel overrides the tracked thinking_level_change.
	msg := piAssistant("2026-12-12T05:08:00Z", "google-vertex", "gemini-3-flash-preview",
		obj{"input": 100, "output": 10, "totalTokens": 110})
	msg["message"].(obj)["thinkingLevel"] = "xhigh"
	if got := mustParse(t, "pi", jl(t, obj{"type": "thinking_level_change", "thinkingLevel": "low"}, msg)).Effort; got != "xhigh" {
		t.Errorf("message thinkingLevel = %q, want xhigh", got)
	}
}

func TestParsePiFallbackTotalAndQualifiedModel(t *testing.T) {
	m := mustParse(t, "pi", jl(t, piAssistant("2026-12-12T05:00:00Z", "acme", "acme/already-qualified",
		obj{"input": 100, "output": 20, "cacheRead": 30, "cacheWrite": 5, "reasoning": 4})))
	if m.Used != 155 || m.Model != "acme/already-qualified" {
		t.Errorf("measurement = %+v", m)
	}
	m = mustParse(t, "pi", jl(t, piAssistant("2026-12-12T05:00:00Z", "", "bare",
		obj{"input": 1, "output": 1, "totalTokens": 2})))
	if m.Model != "bare" {
		t.Errorf("model = %q, want bare", m.Model)
	}
}

func TestParsePiTPSFromDuration(t *testing.T) {
	rec := piAssistant("2026-12-12T05:00:00Z", "p", "m", obj{"input": 10, "output": 100, "totalTokens": 110})
	rec["message"].(obj)["durationMs"] = 4000
	eqTPS(t, mustParse(t, "pi", jl(t, rec)).TPS, 25)
}

func TestParsePiInvalidation(t *testing.T) {
	turn := piAssistant("2026-12-12T05:00:00Z", "p", "m", obj{"input": 10, "output": 5, "totalTokens": 15})
	wantNone(t, "pi", jl(t, turn, obj{"type": "compaction"}))
	wantNone(t, "pi", jl(t, turn, obj{"type": "model_change", "provider": "p", "modelId": "n"}))
	m := mustParse(t, "pi", jl(t, turn, obj{"type": "model_change"},
		piAssistant("2026-12-12T05:10:00Z", "p", "n", obj{"input": 1, "output": 1, "totalTokens": 2})))
	if m.Used != 2 || m.Model != "p/n" {
		t.Errorf("revived measurement = %+v", m)
	}
	// A user message and a message without usage are not measurements.
	wantNone(t, "pi", jl(t,
		obj{"type": "message", "message": obj{"role": "user", "usage": obj{"totalTokens": 5}}},
		obj{"type": "message", "message": obj{"role": "assistant"}},
	))
}

// --- kimi ---

func kimiUsage(timeMs int64, model string, other, cacheRead, cacheCreate, out int, scope string) obj {
	rec := obj{"type": "usage.record", "time": timeMs, "model": model,
		"usage": obj{"inputOther": other, "inputCacheRead": cacheRead, "inputCacheCreation": cacheCreate, "output": out}}
	if scope != "" {
		rec["usageScope"] = scope
	}
	return rec
}

func TestParseKimi(t *testing.T) {
	m := mustParse(t, "kimi", jl(t,
		obj{"type": "profile.bind", "thinkingEffort": "high"},
		obj{"type": "turn.prompt", "time": int64(1796980799000)},
		kimiUsage(1796980809000, "kimi-for-coding", 21299, 100, 50, 200, "turn"),
	))
	if m.Used != 21299+100+50+200 || m.Model != "kimi-for-coding" || m.Effort != "high" || m.Capacity != 0 {
		t.Errorf("measurement = %+v", m)
	}
	eqInt(t, "output", m.Output, 200)
	eqTPS(t, m.TPS, 20) // 200 tokens over 10 s
	if m.ObservedAt.UnixMilli() != 1796980809000 {
		t.Errorf("observed = %v", m.ObservedAt)
	}
}

func TestParseKimiTPSUsesTheLatestStart(t *testing.T) {
	m := mustParse(t, "kimi", jl(t,
		obj{"type": "turn.prompt", "time": int64(1000000)},
		kimiUsage(1010000, "m", 10, 0, 0, 100, ""),
		obj{"type": "tools.settled", "time": int64(1020000)},
		kimiUsage(1024000, "m", 20, 0, 0, 100, ""),
	))
	eqTPS(t, m.TPS, 25) // 100 tokens over the 4 s since tools.settled
	// No start before the record, or a record before its start: no tps.
	if m := mustParse(t, "kimi", jl(t, kimiUsage(1010000, "m", 10, 0, 0, 100, ""))); m.TPS != nil {
		t.Errorf("tps = %v, want nil without a start", *m.TPS)
	}
	if m := mustParse(t, "kimi", jl(t, obj{"type": "turn.prompt", "time": int64(2000000)},
		kimiUsage(1990000, "m", 10, 0, 0, 100, ""))); m.TPS != nil {
		t.Errorf("tps = %v, want nil when the record precedes its start", *m.TPS)
	}
	if m := mustParse(t, "kimi", jl(t, obj{"type": "turn.prompt", "time": int64(1000000)},
		kimiUsage(1010000, "m", 10, 0, 0, 0, ""))); m.TPS != nil {
		t.Errorf("tps = %v, want nil without output tokens", *m.TPS)
	}
}

func TestParseKimiMeasuredOverridesUsedOnly(t *testing.T) {
	m := mustParse(t, "kimi", jl(t,
		obj{"type": "turn.prompt", "time": int64(1000000)},
		kimiUsage(1010000, "m", 10, 0, 0, 100, "turn"),
		obj{"type": "token_counting.measured", "tokens": 32489, "time": int64(1010500)},
	))
	if m.Used != 32489 || m.Model != "m" || m.ObservedAt.UnixMilli() != 1010500 {
		t.Errorf("measurement = %+v", m)
	}
	eqInt(t, "output", m.Output, 100)
	eqTPS(t, m.TPS, 10)
	m = mustParse(t, "kimi", jl(t, kimiUsage(1010000, "m", 10, 0, 0, 100, ""),
		obj{"type": "token_counting.turn_recorded", "tokens": 0, "time": int64(1010900)}))
	if m.Used != 110 {
		t.Errorf("a zero token count must not override: %+v", m)
	}
	// Measured before any usage.record has no model/output to pair with.
	wantNone(t, "kimi", jl(t, obj{"type": "token_counting.measured", "tokens": 100, "time": int64(5)}))
	// Non-turn usage scopes are skipped.
	wantNone(t, "kimi", jl(t, kimiUsage(1010000, "m", 10, 0, 0, 100, "session")))
}

// --- copilot ---

func copilotUsage(ts string, usage obj) obj {
	return obj{"type": "session.usage_record", "timestamp": ts, "data": obj{"usage": usage}}
}

func TestParseCopilot(t *testing.T) {
	m := mustParse(t, "copilot", jl(t,
		obj{"type": "session.start"},
		copilotUsage("2026-12-12T05:00:00Z", obj{"model": "gpt-5.1", "inputTokens": 21913, "outputTokens": 10,
			"reasoningTokens": 5, "maxPromptTokens": 922000, "duration": 5000, "timeToFirstTokenMs": 1000.0}),
		copilotUsage("2026-12-12T05:01:00Z", obj{"model": "gpt-5.1", "inputTokens": 22000, "outputTokens": 100,
			"reasoningTokens": 0, "maxPromptTokens": 922000, "duration": 5000, "timeToFirstTokenMs": 1000.0}),
	))
	if m.Used != 22100 || m.Capacity != 922000 || m.Model != "gpt-5.1" || !m.ObservedAt.Equal(at("2026-12-12T05:01:00Z")) {
		t.Errorf("measurement = %+v", m)
	}
	eqInt(t, "output", m.Output, 100)
	eqTPS(t, m.TPS, 25) // 100 tokens over duration 5000 ms minus 1000 ms to first token
}

func TestParseCopilotTPSVariants(t *testing.T) {
	run := func(usage obj) measurement {
		usage["inputTokens"], usage["maxPromptTokens"] = 100, 1000
		return mustParse(t, "copilot", jl(t, copilotUsage("2026-12-12T05:00:00Z", usage)))
	}
	eqTPS(t, run(obj{"outputTokens": 100, "reasoningTokens": 0, "duration": 4000}).TPS, 25)         // no first-token time
	eqTPS(t, run(obj{"outputTokens": 100, "duration": 4000, "timeToFirstTokenMs": 4000.0}).TPS, 25) // ttft not below duration
	eqTPS(t, run(obj{"outputTokens": 90, "reasoningTokens": 10, "duration": 5000, "timeToFirstTokenMs": 1000.0}).TPS, 25)
	if got := run(obj{"outputTokens": 0, "duration": 4000}).TPS; got != nil {
		t.Errorf("tps = %v, want nil without output", *got)
	}
	if got := run(obj{"outputTokens": 100, "duration": 0}).TPS; got != nil {
		t.Errorf("tps = %v, want nil without duration", *got)
	}
}

func TestParseCopilotSkipsEmptyUsage(t *testing.T) {
	m := mustParse(t, "copilot", jl(t,
		copilotUsage("2026-12-12T05:00:00Z", obj{"inputTokens": 10, "outputTokens": 1, "maxPromptTokens": 50}),
		copilotUsage("2026-12-12T05:01:00Z", obj{"inputTokens": 0, "outputTokens": 0}),
		obj{"type": "session.usage_record", "timestamp": "2026-12-12T05:02:00Z", "data": obj{}},
	))
	if m.Used != 11 {
		t.Errorf("measurement = %+v, want the 05:00 record", m)
	}
	wantNone(t, "copilot", jl(t, obj{"type": "user.message"}))
}

// --- agy and gemini ---

func TestParseAgy(t *testing.T) {
	m := mustParse(t, "agy", jl(t,
		obj{"type": "USER_INPUT", "created_at": "2026-12-12T05:00:00Z"},
		obj{"type": "PLANNER_RESPONSE", "created_at": "2026-12-12T05:00:10Z", "model": "gemini-3.1-pro-preview",
			"input_tokens": 9429, "cache_read_tokens": 100, "output_tokens": 19},
	))
	if m.Used != 9429+100+19 || m.Model != "gemini-3.1-pro-preview" || m.Effort != "" || m.TPS != nil || m.Capacity != 0 ||
		!m.ObservedAt.Equal(at("2026-12-12T05:00:10Z")) {
		t.Errorf("measurement = %+v", m)
	}
	eqInt(t, "output", m.Output, 19)
	// Suffixed agy model splits into family Model and Effort.
	m = mustParse(t, "agy", jl(t,
		obj{"type": "PLANNER_RESPONSE", "created_at": "2026-12-12T05:00:10Z", "model": "gemini-4-carbon-high",
			"input_tokens": 100, "output_tokens": 10},
	))
	if m.Model != "gemini-4-carbon" || m.Effort != "high" {
		t.Errorf("agy suffixed measurement = %+v, want gemini-4-carbon / high", m)
	}
	wantNone(t, "agy", jl(t, obj{"type": "USER_INPUT"}))
	wantNone(t, "agy", jl(t, obj{"type": "PLANNER_RESPONSE", "input_tokens": 0, "output_tokens": 0}))
}

func TestParseGemini(t *testing.T) {
	m := mustParse(t, "gemini", jl(t,
		obj{"sessionId": "x"},
		obj{"type": "user", "timestamp": "2026-12-12T05:00:00Z"},
		obj{"type": "gemini", "timestamp": "2026-12-12T05:00:10Z", "model": "gemini-3-pro",
			"tokens": obj{"input": 1000, "output": 50, "cached": 200, "thoughts": 30, "tool": 0, "total": 1080}},
	))
	if m.Used != 1080 || m.Model != "gemini-3-pro" || m.TPS != nil || !m.ObservedAt.Equal(at("2026-12-12T05:00:10Z")) {
		t.Errorf("measurement = %+v", m)
	}
	eqInt(t, "output", m.Output, 80)
	m = mustParse(t, "gemini", jl(t, obj{"type": "gemini", "timestamp": "2026-12-12T05:00:10Z",
		"tokens": obj{"input": 10, "output": 5, "thoughts": 3, "tool": 2}}))
	if m.Used != 20 || m.Model != "" {
		t.Errorf("fallback sum measurement = %+v", m)
	}
	wantNone(t, "gemini", jl(t, obj{"type": "gemini", "timestamp": "2026-12-12T05:00:10Z"}))
}

// --- opencode export ---

func opencodeDoc(t *testing.T, info obj, messages ...obj) []byte {
	t.Helper()
	for _, m := range messages {
		m["content"] = statsMarker
	}
	out, err := json.Marshal(obj{"info": info, "messages": messages})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestParseOpencode(t *testing.T) {
	doc := opencodeDoc(t, obj{"model": obj{"id": "fallback-model"}, "time": obj{"updated": int64(1796306449000)}},
		obj{"type": "user"},
		obj{"type": "assistant", "model": obj{"id": "gpt-x#high", "providerID": "acme"},
			"tokens": obj{"input": 7997, "output": 45, "reasoning": 81, "cache": obj{"read": 1024, "write": 2}},
			"time":   obj{"created": int64(1796306439529), "firstToken": int64(1796306442000), "completed": int64(1796306447000)}},
	)
	m := mustParse(t, "export", doc)
	if m.Used != 7997+45+81+1024+2 || m.Model != "acme/gpt-x" || m.Effort != "high" || m.Capacity != 0 || m.ObservedAt.UnixMilli() != 1796306447000 {
		t.Errorf("measurement = %+v", m)
	}
	eqInt(t, "output", m.Output, 126)
	eqTPS(t, m.TPS, 25.2) // 126 tokens over 5 s from first token
	// Variant field fallback when model id carries no #variant.
	docVariant := opencodeDoc(t, obj{},
		obj{"type": "assistant", "variant": "medium", "model": obj{"id": "gpt-x", "providerID": "acme"},
			"tokens": obj{"input": 10, "output": 5}})
	if m := mustParse(t, "export", docVariant); m.Model != "acme/gpt-x" || m.Effort != "medium" {
		t.Errorf("variant field measurement = %+v, want acme/gpt-x / medium", m)
	}
}

func TestParseOpencodeVariants(t *testing.T) {
	tokens := obj{"input": 100, "output": 50, "reasoning": 0, "cache": obj{"read": 0, "write": 0}}
	// No first token: tps counts from creation. "auto" and no model fall back to info.model.id.
	m := mustParse(t, "export", opencodeDoc(t, obj{"model": obj{"id": "fallback-model"}},
		obj{"type": "assistant", "model": obj{"id": "auto", "providerID": "acme"}, "tokens": tokens,
			"time": obj{"created": int64(1000000), "completed": int64(1010000)}}))
	if m.Model != "fallback-model" {
		t.Errorf("model = %q, want fallback-model", m.Model)
	}
	eqTPS(t, m.TPS, 5)
	// No timing at all: null tps; observed from created, then info.time.updated.
	m = mustParse(t, "export", opencodeDoc(t, obj{"time": obj{"updated": int64(1796306449000)}},
		obj{"type": "assistant", "tokens": tokens, "time": obj{"created": int64(1796306439000)}}))
	if m.TPS != nil || m.Model != "" || m.ObservedAt.UnixMilli() != 1796306439000 {
		t.Errorf("measurement = %+v", m)
	}
	m = mustParse(t, "export", opencodeDoc(t, obj{"time": obj{"updated": int64(1796306449000)}},
		obj{"type": "assistant", "tokens": tokens}))
	if m.ObservedAt.UnixMilli() != 1796306449000 {
		t.Errorf("observed = %v, want info.time.updated", m.ObservedAt)
	}
	// The latest assistant message with tokens wins; one without tokens is skipped.
	m = mustParse(t, "export", opencodeDoc(t, obj{},
		obj{"type": "assistant", "tokens": obj{"input": 1, "output": 1}, "time": obj{"completed": int64(1000)}},
		obj{"type": "assistant", "tokens": obj{"input": 5, "output": 5}, "time": obj{"completed": int64(2000)}},
		obj{"type": "assistant"},
	))
	if m.Used != 10 {
		t.Errorf("used = %d, want the latest with tokens", m.Used)
	}
	wantNone(t, "export", opencodeDoc(t, obj{}, obj{"type": "user"}))
	if _, err := parseStats("export", []byte("not json")); !errors.Is(err, ErrNoMeasurement) {
		t.Errorf("malformed export error = %v, want ErrNoMeasurement", err)
	}
}

// --- shared ---

func TestParseStatsToleratesGarbageLinesAndNeverEchoesContent(t *testing.T) {
	data := append([]byte("not json\n{\"type\":\n"), jl(t,
		claudeAssistant("2026-12-12T05:00:00Z", "m", false, 1, 0, 0, 1))...)
	data = append(data, []byte("\n\n   \n")...)
	m := mustParse(t, "claude", data)
	if m.Used != 2 {
		t.Errorf("measurement = %+v", m)
	}
	for _, reader := range []string{"codex", "claude", "pi", "kimi", "copilot", "agy", "gemini", "export"} {
		_, err := parseStats(reader, jl(t, obj{"type": "user"}))
		if err != nil && strings.Contains(err.Error(), statsMarker) {
			t.Errorf("%s error echoes content: %v", reader, err)
		}
	}
	if _, err := parseStats("nope", nil); err == nil {
		t.Error("an unknown reader must be an error")
	}
}

func TestReadStatsTailDropsAPartialFirstLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	line1 := `{"n":1,"pad":"` + strings.Repeat("x", 100) + `"}` + "\n"
	line2 := `{"n":2}` + "\n"
	if err := os.WriteFile(path, []byte(line1+line2), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readStatsTail(path, int64(len(line2)+10)) // cuts inside line1
	if err != nil || string(got) != line2 {
		t.Errorf("tail = %q, %v; want only the whole second line", got, err)
	}
	got, err = readStatsTail(path, 1<<20) // whole file
	if err != nil || string(got) != line1+line2 {
		t.Errorf("whole read = %q, %v", got, err)
	}
	if _, err := readStatsTail(t.TempDir(), 100); err == nil {
		t.Error("a directory must not read")
	}
}

func TestReadStatsTailCutAtALineBoundaryKeepsTheLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	line1, line2 := "{\"n\":1}\n", "{\"n\":2}\n"
	if err := os.WriteFile(path, []byte(line1+line2), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readStatsTail(path, int64(len(line2)))
	if err != nil || string(got) != line2 {
		t.Errorf("tail = %q, %v; want the complete second line", got, err)
	}
}
