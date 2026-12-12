package models

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
		{"claude", "opus", 200000},
		{"claude", "sonnet", 200000},
		{"claude", "haiku", 200000},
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
		{"pi", "gemini-x", 1000000},
		{"opencode", "anthropic/claude-opus-4-6", 200000},
		{"opencode", "moonshot/kimi-k3", 262144},
		{"claude", "gpt-5", 258400},
		{"codex", "claude-opus", 200000},
		{"kimi", "gpt-5", 258400},
	}
	for _, tc := range cases {
		wantWindow(t, tc.cli+"/"+tc.model, DefaultContextWindow(tc.cli, tc.model), tc.want)
	}
	for _, tc := range [][2]string{{"claude", ""}, {"pi", "mystery-model"}, {"opencode", "acme/custom-model"}, {"kimi", "claude"}} {
		if got := DefaultContextWindow(tc[0], tc[1]); got != nil {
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
	wantWindow(t, "cache beats family", ContextWindowFor(def, "kimi-for-coding"), 300000)
	wantWindow(t, "exact provider id", ContextWindowFor(def, "openrouter/acme/inkling"), 524288)
	wantWindow(t, "family fallback", ContextWindowFor(def, "kimi-k2"), 262144)
	if got := ContextWindowFor(def, "mystery-model"); got != nil {
		t.Errorf("unknown model window = %d, want nil", *got)
	}
	if got := ContextWindowFor(def, ""); got != nil {
		t.Errorf("empty model window = %d, want nil", *got)
	}
}

func TestContextWindowForWithoutCache(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	wantWindow(t, "claude", ContextWindowFor(shippedDef(t, "claude"), "claude-sonnet-4-5"), 200000)
	wantWindow(t, "pi gemini family", ContextWindowFor(shippedDef(t, "pi"), "google-vertex/gemini-4-argon"), 1000000)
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
