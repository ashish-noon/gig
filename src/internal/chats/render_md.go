package chats

import (
	"encoding/json"
	"fmt"
	"strings"
)

// WriteRenderedMarkdown atomically writes rendered Markdown to path with
// private 0600 permissions.
func WriteRenderedMarkdown(path string, content []byte) error {
	return writePrivateAtomic(path, content)
}

// RenderMarkdown formats a stored snapshot bundle as human- and agent-readable
// Markdown, preserving full tool call inputs and outputs.
func RenderMarkdown(b Bundle) string {
	var out strings.Builder
	writeMDHeader(&out, b.Manifest)
	if strings.TrimSpace(b.Summary) != "" {
		out.WriteString("\n## Summary\n\n")
		out.WriteString(strings.TrimSpace(b.Summary))
		out.WriteByte('\n')
	}
	for _, t := range b.Turns {
		writeMDTurn(&out, t)
	}
	return out.String()
}

func writeMDHeader(out *strings.Builder, m Manifest) {
	fmt.Fprintf(out, "# Chat Export %s\n\n", m.ID)
	fmt.Fprintf(out, "- **Origin**: `%s:%s`\n", m.Origin.CLI, m.Origin.ID)
	if m.ExportedAt != "" {
		fmt.Fprintf(out, "- **Exported**: %s\n", m.ExportedAt)
	}
	if m.Parent != "" {
		fmt.Fprintf(out, "- **Parent**: `%s`\n", m.Parent)
	}
	if m.Origin.Cwd != "" {
		fmt.Fprintf(out, "- **Cwd**: `%s`\n", m.Origin.Cwd)
	}
	if m.Origin.Model != "" {
		fmt.Fprintf(out, "- **Model**: `%s`\n", m.Origin.Model)
	}
	if m.Origin.Host != "" {
		fmt.Fprintf(out, "- **Host**: `%s`\n", m.Origin.Host)
	}
	if m.Redacted {
		out.WriteString("- **Redacted**: true\n")
	}
}

func writeMDTurn(out *strings.Builder, t Turn) {
	heading := mdRoleHeading(t.Role)
	var meta []string
	if t.Model != "" {
		meta = append(meta, t.Model)
	}
	if t.Ts != "" {
		meta = append(meta, t.Ts)
	}
	if len(meta) > 0 {
		fmt.Fprintf(out, "\n## %s (%s)\n", heading, strings.Join(meta, " · "))
	} else {
		fmt.Fprintf(out, "\n## %s\n", heading)
	}
	for _, p := range t.Parts {
		writeMDPart(out, p)
	}
}

func mdRoleHeading(role string) string {
	switch role {
	case RoleUser:
		return "User"
	case RoleAssistant:
		return "Assistant"
	case RoleSystem:
		return "System"
	default:
		return role
	}
}

func writeMDPart(out *strings.Builder, p Part) {
	switch p.Type {
	case PartTypeText:
		if p.Text != "" {
			out.WriteByte('\n')
			out.WriteString(strings.TrimRight(p.Text, "\n"))
			out.WriteByte('\n')
		}
	case PartTypeThinking:
		if p.Text != "" {
			out.WriteString("\n> **Thinking:**\n")
			for _, line := range strings.Split(strings.TrimRight(p.Text, "\n"), "\n") {
				out.WriteString("> ")
				out.WriteString(line)
				out.WriteByte('\n')
			}
		}
	case PartTypeToolUse:
		name := p.Name
		if name == "" {
			name = "tool"
		}
		if p.ID != "" {
			fmt.Fprintf(out, "\n**Tool Call: `%s`** (id: `%s`)\n\n", name, p.ID)
		} else {
			fmt.Fprintf(out, "\n**Tool Call: `%s`**\n\n", name)
		}
		writeFencedBlock(out, "json", formatAnyBlock(p.Input))
	case PartTypeToolResult:
		name := p.Name
		if name == "" {
			name = "tool"
		}
		status := ""
		if p.IsError {
			status = ", error"
		}
		if p.ToolUseID != "" {
			fmt.Fprintf(out, "\n**Tool Result: `%s`** (call: `%s`%s)\n\n", name, p.ToolUseID, status)
		} else {
			fmt.Fprintf(out, "\n**Tool Result: `%s`**%s\n\n", name, status)
		}
		writeFencedBlock(out, "", formatAnyBlock(p.Output))
	}
}

func formatAnyBlock(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	encoded, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(encoded)
}

func writeFencedBlock(out *strings.Builder, lang, body string) {
	fence := "```"
	for strings.Contains(body, fence) {
		fence += "`"
	}
	out.WriteString(fence)
	out.WriteString(lang)
	out.WriteByte('\n')
	out.WriteString(strings.TrimRight(body, "\n"))
	out.WriteByte('\n')
	out.WriteString(fence)
	out.WriteByte('\n')
}
