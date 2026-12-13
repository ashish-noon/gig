package models

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

func intPtr(v int) *int { return &v }

func wantWindow(t *testing.T, label string, got *int, want int) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s context window = %v, want %d", label, got, want)
	}
}

func TestCodexContextWindow(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	env := defaultEnvironment()
	env.run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte(`{"models":[
			{"slug":"a","visibility":"list","context_window":500000,"max_context_window":872000},
			{"slug":"b","visibility":"list","context_window":0,"max_context_window":272000},
			{"slug":"c","visibility":"list"}]}`), nil
	}
	rows, _, err := discoverCodex(env)
	if err != nil {
		t.Fatal(err)
	}
	wantWindow(t, "a", findRow(rows, "a").ContextWindow, 500000)
	wantWindow(t, "b (max_context_window fallback)", findRow(rows, "b").ContextWindow, 272000)
	if got := findRow(rows, "c").ContextWindow; got != nil {
		t.Errorf("c context window = %d, want nil", *got)
	}
}

func TestKimiContextWindow(t *testing.T) {
	home := t.TempDir()
	writeTestFile(t, filepath.Join(home, ".kimi-code", "config.toml"), `default_model = "x"
[models."openrouter/big"]
max_context_size = 1048576
display_name = "Big"

[models.small]
max_context_size = 8192 # a comment

[models.none]
display_name = "No size"

[models.bad]
max_context_size = "oops"
`)
	t.Setenv("HOME", home)
	rows, _, err := discoverKimi(defaultEnvironment())
	if err != nil {
		t.Fatal(err)
	}
	wantWindow(t, "big", findRow(rows, "openrouter/big").ContextWindow, 1048576)
	wantWindow(t, "small", findRow(rows, "small").ContextWindow, 8192)
	if findRow(rows, "none").ContextWindow != nil || findRow(rows, "bad").ContextWindow != nil {
		t.Errorf("a missing or non-integer max_context_size must leave the window nil: %+v %+v",
			findRow(rows, "none"), findRow(rows, "bad"))
	}
	if findRow(rows, "openrouter/big").Label != "Big" {
		t.Errorf("display_name no longer read: %+v", findRow(rows, "openrouter/big"))
	}
}

func TestParsePiContext(t *testing.T) {
	cases := map[string]int{"1.0M": 1000000, "131.1K": 131100, "200K": 200000, "2M": 2000000, "8192": 8192}
	for in, want := range cases {
		got, ok := parsePiContext(in)
		if !ok || got != want {
			t.Errorf("parsePiContext(%q) = %d, %v; want %d", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "-", "K", "abc", "0", "-5K", "1.2.3M"} {
		if got, ok := parsePiContext(bad); ok {
			t.Errorf("parsePiContext(%q) = %d, true; want false", bad, got)
		}
	}
}

func TestPiContextWindowColumn(t *testing.T) {
	rows := parsePiTable([]byte("provider model context max-out thinking images\n" +
		"google-vertex  gemini-x  1.0M  65.5K  yes  yes\n" +
		"acme  tiny  131.1K  4K  no  no\n" +
		"acme  odd  -  4K  yes  no\n"))
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	wantWindow(t, "gemini-x", rows[0].ContextWindow, 1000000)
	wantWindow(t, "tiny", rows[1].ContextWindow, 131100)
	if rows[2].ContextWindow != nil {
		t.Errorf("an unparseable context column must leave the window nil, got %d", *rows[2].ContextWindow)
	}
}

func TestDefaultContextWindow(t *testing.T) {
	cases := []struct {
		cli, model string
		want       int
	}{
		{"claude", "claude-opus-4-5", 200000},
		{"gemini", "gemini-3-pro", 1000000},
		{"agy", "gemini-3.1-pro-preview", 1000000},
		{"agy", "google/gemini-3-flash", 1000000},
		{"codex", "gpt-6.2-sol", 258400},
		{"copilot", "gpt-5.1", 258400},
		{"kimi", "kimi-for-coding", 262144},
		{"kimi", "moonshot/kimi-k3", 262144},
		{"claude", "Claude-Opus-4-5", 200000},
		{"pi", "google-vertex/gemini-4-argon", 1000000},
		{"pi", "gemini-4-flash", 1000000},
		{"opencode", "anthropic/claude-opus-4-6", 1000000},
		{"opencode", "moonshot/kimi-k3", 262144},
		{"claude", "gpt-5", 258400},
		{"kimi", "gpt-5", 258400},
	}
	for _, tc := range cases {
		got, _ := resolveCapacity(tc.model, nil, nil)
		wantWindow(t, tc.cli+"/"+tc.model, got, tc.want)
	}
	for _, tc := range [][2]string{{"claude", ""}, {"pi", "mystery-model"}, {"opencode", "acme/custom-model"}, {"kimi", "claude"}} {
		if got, _ := resolveCapacity(tc[1], nil, nil); got != nil {
			t.Errorf("DefaultContextWindow(%q, %q) = %d, want nil", tc[0], tc[1], *got)
		}
	}
}

func TestMergePreservesContextWindow(t *testing.T) {
	def := argvDef("x", []string{"x"}, "m")
	found := Found{Models: []Row{
		{ID: "m", Source: SourceTool, ContextWindow: intPtr(1234)},
		{ID: "n", Source: SourceTool},
	}}
	rows := Merge(found, def)
	wantWindow(t, "m", findRow(rows, "m").ContextWindow, 1234)
	if findRow(rows, "n").ContextWindow != nil {
		t.Error("Merge must not invent a window from the family table")
	}

	// A lower-ranked row fills a nil window on the winner.
	merged := mergePair(Row{ID: "m", Source: SourceTool}, Row{ID: "m", Source: SourceAlias, ContextWindow: intPtr(77)})
	wantWindow(t, "filled", merged.ContextWindow, 77)
	// The winner's own window wins.
	merged = mergePair(Row{ID: "m", Source: SourceTool, ContextWindow: intPtr(1)}, Row{ID: "m", Source: SourceAlias, ContextWindow: intPtr(2)})
	wantWindow(t, "winner", merged.ContextWindow, 1)
}

func TestCapacityPredecessor(t *testing.T) {
	rows := []Row{
		{ID: "gpt-5.9-mini", ContextWindow: intPtr(900)},
		{ID: "gpt-5.10-mini", ContextWindow: intPtr(1000)},
		{ID: "gpt-5.12-mini", ContextWindow: intPtr(1200)},
		{ID: "gpt-5.11", ContextWindow: intPtr(1100)},
		{ID: "other/gpt-5.11-mini", ContextWindow: intPtr(911)},
		{ID: "gemini-3.1-pro", ContextWindow: intPtr(310)},
		{ID: "kimi-k3.1-pro", ContextWindow: intPtr(301)},
	}
	for _, tc := range []struct {
		model  string
		want   int
		source string
	}{
		{"claude-fable-5.4", 1000000, "inferred"},
		{"anthropic/claude-fable-5-4", 1000000, "inferred"},
		{"claude-fable-4", 0, ""},
		{"claude-fable-5-20261213", 0, ""},
		{"gpt-5.11-mini", 1000, "inferred"},
		{"gpt-5.10-mini", 1000, "catalog"},
		{"other/gpt-5.12-mini", 911, "inferred"},
		{"gpt-5.8-mini", 258400, "inferred"},
		{"gemini-3.2-pro", 310, "inferred"},
		{"kimi-k3.2-pro", 301, "inferred"},
		{"acme/custom-model", 0, ""},
		{"claude-unreleased-1", 0, ""},
		{"opus", 0, ""},
		{"fable", 0, ""},
	} {
		got, source := resolveCapacity(tc.model, rows, nil)
		if source != tc.source || (tc.want == 0) != (got == nil) || got != nil && *got != tc.want {
			t.Errorf("%s: capacity %v (%s), want %d (%s)", tc.model, got, source, tc.want, tc.source)
		}
	}
}

func TestClaudePublishedCatalogInStats(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	file := filepath.Join(dir, "cache", "model-catalog", "published-test.json")
	writeTestFile(t, file, `{"fetchedAt":42,"document":{"surfaces":{"cc":{"model_selector_config":[{"id":"cc",
		"models":[{"id":"claude-fable-5-3","runtime":{"max_input_tokens":800000}}],
		"provider_alias_targets":{"fable":{"default":"claude-fable-5-3"}}}]}}}}`)
	def := shippedDef(t, "claude")
	answer := Lookup([]*clis.Definition{def}, Options{Refresh: true})[0]
	if answer.From != FromDiscovered || len(answer.Warnings) > 0 {
		t.Fatalf("discovery: %+v", answer)
	}
	if row := findRow(answer.Models, "claude-fable-5-3"); row != nil {
		t.Fatal("the published catalog added an unconfigured picker option")
	}
	for _, tc := range []struct{ model, source string }{
		{"claude-fable-5-3", "catalog"}, {"fable", "catalog"}, {"claude-fable-5.4", "inferred"},
	} {
		got, source := ContextWindowFor(def, tc.model)
		wantWindow(t, tc.model, got, 800000)
		if source != tc.source {
			t.Errorf("%s: source = %s, want %s", tc.model, source, tc.source)
		}
	}
}

func TestContextWindowFor(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	def := shippedDef(t, "kimi")
	writeEntry(entryPath(filepath.Join(state, "gig"), "kimi"), Entry{
		CLI:       "kimi",
		FetchedAt: time.Now().Add(-100 * time.Hour), // a stale entry is still used
		Discover:  *def.Discover,
		Models: []Row{
			{ID: "kimi-for-coding", Source: SourceTool, ContextWindow: intPtr(300000)},
			{ID: "openrouter/acme/inkling", Source: SourceTool, ContextWindow: intPtr(524288)},
		},
	})
	checkContextWindow(t, def, "kimi-for-coding", 300000)
	checkContextWindow(t, def, "openrouter/acme/inkling", 524288)
	checkContextWindow(t, def, "kimi-k2", 262144)
	if got, _ := ContextWindowFor(def, "mystery-model"); got != nil {
		t.Errorf("unknown model window = %d, want nil", *got)
	}
	if got, _ := ContextWindowFor(def, ""); got != nil {
		t.Errorf("empty model window = %d, want nil", *got)
	}
}

func checkContextWindow(t *testing.T, def *clis.Definition, model string, want int) {
	t.Helper()
	got, _ := ContextWindowFor(def, model)
	wantWindow(t, model, got, want)
}

func TestContextWindowForWithoutCache(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	checkContextWindow(t, shippedDef(t, "claude"), "claude-sonnet-4-5", 200000)
	checkContextWindow(t, shippedDef(t, "pi"), "google-vertex/gemini-4-argon", 1000000)
}

func TestRowJSONContextWindow(t *testing.T) {
	with, _ := json.Marshal(Row{ID: "a", Efforts: []string{}, ContextWindow: intPtr(5)})
	if !strings.Contains(string(with), `"context_window":5`) {
		t.Errorf("row JSON %s lacks context_window", with)
	}
	without, _ := json.Marshal(Row{ID: "a", Efforts: []string{}})
	if strings.Contains(string(without), "context_window") {
		t.Errorf("row JSON %s carries an unknown context_window", without)
	}
}
