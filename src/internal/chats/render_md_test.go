package chats

import (
	"strings"
	"testing"
)

func TestRenderMarkdown_WithSummaryAndTools(t *testing.T) {
	b := Bundle{
		Manifest: Manifest{
			Schema:     1,
			ID:         "261215-k8m2p4",
			ExportedAt: "2026-12-15T15:30:00Z",
			Origin: Origin{
				CLI:   "claude",
				ID:    "6f1c2a9e-0000-4000-8000-000000000001",
				Cwd:   "/repo/gig",
				Model: "claude-opus-4-6",
			},
			Parent:     "261214-a1b2c3",
			TurnCount:  3,
			HasSummary: true,
		},
		Summary: "Implemented the export pipeline.",
		Turns: []Turn{
			{
				Seq:   1,
				Ts:    "2026-12-15T10:00:00Z",
				Role:  RoleUser,
				Parts: []Part{{Type: PartTypeText, Text: "Read main.go"}},
			},
			{
				Seq:   2,
				Ts:    "2026-12-15T10:00:02Z",
				Role:  RoleAssistant,
				Model: "claude-opus-4-6",
				Parts: []Part{
					{Type: PartTypeThinking, Text: "Checking main.go first"},
					{Type: PartTypeToolUse, ID: "call_1", Name: "Read", Input: map[string]any{"path": "main.go"}},
				},
			},
			{
				Seq:  3,
				Ts:   "2026-12-15T10:00:03Z",
				Role: RoleUser,
				Parts: []Part{
					{Type: PartTypeToolResult, ToolUseID: "call_1", Name: "Read", Output: "package main\nfunc main() {}", IsError: false},
				},
			},
		},
	}

	md := RenderMarkdown(b)
	for _, want := range []string{
		"# Chat Export 261215-k8m2p4",
		"claude:6f1c2a9e-0000-4000-8000-000000000001",
		"/repo/gig",
		"claude-opus-4-6",
		"261214-a1b2c3",
		"## Summary",
		"Implemented the export pipeline.",
		"## User",
		"Read main.go",
		"## Assistant",
		"Checking main.go first",
		"Tool Call: `Read`",
		`"path": "main.go"`,
		"Tool Result: `Read`",
		"package main\nfunc main() {}",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
}

func TestRenderMarkdown_WithoutSummaryAndFenceEscaping(t *testing.T) {
	b := Bundle{
		Manifest: Manifest{
			Schema:     1,
			ID:         "261215-abc123",
			ExportedAt: "2026-12-15T15:30:00Z",
			Origin:     Origin{CLI: "codex", ID: "uuid-1"},
			TurnCount:  1,
		},
		Turns: []Turn{
			{
				Seq:  1,
				Role: RoleUser,
				Parts: []Part{{
					Type:   PartTypeToolResult,
					Name:   "Bash",
					Output: "```sh\necho inside\n```",
				}},
			},
		},
	}
	md := RenderMarkdown(b)
	if strings.Contains(md, "## Summary") {
		t.Errorf("unexpected ## Summary when summary is absent:\n%s", md)
	}
	if !strings.Contains(md, "````") {
		t.Errorf("expected extended fence ```` around triple-backtick output:\n%s", md)
	}
}
