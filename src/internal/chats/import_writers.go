package chats

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/sahil87/gig/internal/clis"
)

type sessionWriter interface {
	WriteNative(b Bundle, newID, targetCwd string, now time.Time) (string, error)
	CloneNativeFile(srcPath, newID, targetCwd string, now time.Time) (string, error)
	WriteCanonical(b Bundle, newID, targetCwd string, now time.Time) (string, error)
}

var importWriters = map[string]sessionWriter{
	clis.ChatReaderClaude:  claudeWriter{},
	clis.ChatReaderCodex:   codexWriter{},
	clis.ChatReaderPi:      piWriter{},
	clis.ChatReaderCopilot: copilotWriter{},
}

func writePrivateAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, bundleDirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gig-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(bundleFileMode); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// writeExclusiveSession creates path atomically without ever overwriting an
// existing session file.
func writeExclusiveSession(path string, data []byte, dirMode, fileMode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("session file %s already exists", path)
	}
	tmp, err := os.CreateTemp(dir, ".gig-import-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(fileMode); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmpName, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("session file %s already exists", path)
		}
		return err
	}
	_ = os.Remove(tmpName)
	cleanup = false
	return nil
}

type syntheticMessage struct {
	Role string
	Ts   string
	Text string
}

// flattenCanonicalMessages converts canonical turns (and optional summary) into
// provider-safe user/assistant text messages with full tool inputs & outputs
// preserved and unsigned thinking signatures excluded.
func flattenCanonicalMessages(b Bundle, now time.Time) []syntheticMessage {
	defaultTS := now.UTC().Format(time.RFC3339)
	var msgs []syntheticMessage
	if strings.TrimSpace(b.Summary) != "" {
		msgs = append(msgs, syntheticMessage{
			Role: RoleUser,
			Ts:   defaultTS,
			Text: "[Imported Chat Summary]\n\n" + strings.TrimSpace(b.Summary),
		})
	}
	for _, t := range b.Turns {
		text := formatCanonicalTurnParts(t.Parts)
		if strings.TrimSpace(text) == "" {
			continue
		}
		role := t.Role
		if role != RoleAssistant {
			role = RoleUser
			if t.Role == RoleSystem {
				text = "[System]\n" + text
			}
		}
		ts := t.Ts
		if ts == "" {
			ts = defaultTS
		}
		msgs = append(msgs, syntheticMessage{Role: role, Ts: ts, Text: text})
	}
	return msgs
}

func formatCanonicalTurnParts(parts []Part) string {
	var sections []string
	var thinkingOnly []string
	for _, p := range parts {
		switch p.Type {
		case PartTypeText:
			if p.Text != "" {
				sections = append(sections, p.Text)
			}
		case PartTypeThinking:
			if p.Text != "" {
				thinkingOnly = append(thinkingOnly, "[Reasoning]\n"+p.Text)
			}
		case PartTypeToolUse:
			name := p.Name
			if name == "" {
				name = "tool"
			}
			sections = append(sections, fmt.Sprintf("[Tool Call: %s]\n%s", name, formatAnyBlock(p.Input)))
		case PartTypeToolResult:
			name := p.Name
			if name == "" {
				name = "tool"
			}
			label := fmt.Sprintf("[Tool Result: %s]", name)
			if p.IsError {
				label = fmt.Sprintf("[Tool Result: %s (error)]", name)
			}
			sections = append(sections, fmt.Sprintf("%s\n%s", label, formatAnyBlock(p.Output)))
		}
	}
	if len(sections) == 0 && len(thinkingOnly) > 0 {
		return strings.Join(thinkingOnly, "\n\n")
	}
	return strings.Join(sections, "\n\n")
}

// --- claude ---

type claudeWriter struct{}

func (w claudeWriter) WriteNative(b Bundle, newID, targetCwd string, now time.Time) (string, error) {
	return w.CloneNativeFile(filepath.Join(b.NativeDir, "session.jsonl"), newID, targetCwd, now)
}

func (claudeWriter) CloneNativeFile(srcPath, newID, targetCwd string, _ time.Time) (string, error) {
	raw, err := readRegularBounded(srcPath, MaxTranscriptBytes)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	wroteCwd := false
	forEachLine(raw, func(line []byte) {
		var rec map[string]any
		if json.Unmarshal(line, &rec) != nil {
			out.Write(line)
			out.WriteByte('\n')
			return
		}
		if _, has := rec["sessionId"]; has {
			rec["sessionId"] = newID
		}
		if _, has := rec["cwd"]; has {
			rec["cwd"] = targetCwd
			wroteCwd = true
		} else if !wroteCwd && (rec["type"] == "user" || rec["type"] == "assistant") {
			rec["cwd"] = targetCwd
			rec["sessionId"] = newID
			wroteCwd = true
		}
		encoded, err := json.Marshal(rec)
		if err != nil {
			out.Write(line)
		} else {
			out.Write(encoded)
		}
		out.WriteByte('\n')
	})
	dst := filepath.Join(readerRoot(clis.ChatReaderClaude), "projects", claudeSlug(targetCwd), newID+".jsonl")
	if err := writeExclusiveSession(dst, out.Bytes(), 0o755, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

func (claudeWriter) WriteCanonical(b Bundle, newID, targetCwd string, now time.Time) (string, error) {
	var out bytes.Buffer
	var prevUUID any
	for _, msg := range flattenCanonicalMessages(b, now) {
		msgID, err := newUUIDv4()
		if err != nil {
			return "", err
		}
		rec := map[string]any{
			"type":        msg.Role,
			"uuid":        msgID,
			"parentUuid":  prevUUID,
			"timestamp":   msg.Ts,
			"isSidechain": false,
			"sessionId":   newID,
			"cwd":         targetCwd,
			"message": map[string]any{
				"role":    msg.Role,
				"content": []map[string]any{{"type": "text", "text": msg.Text}},
			},
		}
		encoded, err := json.Marshal(rec)
		if err != nil {
			return "", err
		}
		out.Write(encoded)
		out.WriteByte('\n')
		prevUUID = msgID
	}
	dst := filepath.Join(readerRoot(clis.ChatReaderClaude), "projects", claudeSlug(targetCwd), newID+".jsonl")
	if err := writeExclusiveSession(dst, out.Bytes(), 0o755, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

// --- codex ---

type codexWriter struct{}

func codexSessionPath(newID string, now time.Time) string {
	utc := now.UTC()
	return filepath.Join(
		readerRoot(clis.ChatReaderCodex),
		"sessions",
		utc.Format("2006"),
		utc.Format("01"),
		utc.Format("02"),
		fmt.Sprintf("rollout-%s-%s.jsonl", utc.Format("2006-01-02T15-04-05"), newID),
	)
}

func (w codexWriter) WriteNative(b Bundle, newID, targetCwd string, now time.Time) (string, error) {
	return w.CloneNativeFile(filepath.Join(b.NativeDir, "session.jsonl"), newID, targetCwd, now)
}

func (codexWriter) CloneNativeFile(srcPath, newID, targetCwd string, now time.Time) (string, error) {
	raw, err := readRegularBounded(srcPath, MaxTranscriptBytes)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	forEachLine(raw, func(line []byte) {
		var rec map[string]any
		if json.Unmarshal(line, &rec) != nil {
			out.Write(line)
			out.WriteByte('\n')
			return
		}
		if payload, ok := rec["payload"].(map[string]any); ok {
			switch rec["type"] {
			case "session_meta":
				payload["id"] = newID
				if _, has := payload["session_id"]; has {
					payload["session_id"] = newID
				}
				payload["cwd"] = targetCwd
			case "turn_context":
				if _, has := payload["cwd"]; has {
					payload["cwd"] = targetCwd
				}
			}
		}
		encoded, err := json.Marshal(rec)
		if err != nil {
			out.Write(line)
		} else {
			out.Write(encoded)
		}
		out.WriteByte('\n')
	})
	dst := codexSessionPath(newID, now)
	if err := writeExclusiveSession(dst, out.Bytes(), 0o755, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

func (codexWriter) WriteCanonical(b Bundle, newID, targetCwd string, now time.Time) (string, error) {
	var out bytes.Buffer
	nowStr := now.UTC().Format(time.RFC3339)
	meta := map[string]any{
		"timestamp": nowStr,
		"type":      "session_meta",
		"payload": map[string]any{
			"id":        newID,
			"timestamp": nowStr,
			"cwd":       targetCwd,
		},
	}
	turnCtx := map[string]any{
		"timestamp": nowStr,
		"type":      "turn_context",
		"payload":   map[string]any{"cwd": targetCwd},
	}
	for _, rec := range []any{meta, turnCtx} {
		if err := writeJSONLine(&out, rec); err != nil {
			return "", err
		}
	}
	for _, msg := range flattenCanonicalMessages(b, now) {
		contentType := "input_text"
		if msg.Role == RoleAssistant {
			contentType = "output_text"
		}
		rec := map[string]any{
			"timestamp": msg.Ts,
			"type":      "response_item",
			"payload": map[string]any{
				"type":    "message",
				"role":    msg.Role,
				"content": []map[string]any{{"type": contentType, "text": msg.Text}},
			},
		}
		if err := writeJSONLine(&out, rec); err != nil {
			return "", err
		}
	}
	dst := codexSessionPath(newID, now)
	if err := writeExclusiveSession(dst, out.Bytes(), 0o755, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

// --- pi ---

type piWriter struct{}

func piSlug(cwd string) string {
	trimmed := strings.Trim(cwd, string(os.PathSeparator)+"/")
	if trimmed == "" {
		return "--root--"
	}
	replacer := strings.NewReplacer("/", "-", string(os.PathSeparator), "-", ":", "-")
	return "--" + replacer.Replace(trimmed) + "--"
}

func piSessionPath(newID, targetCwd string, now time.Time) string {
	stamp := now.UTC().Format("2006-01-02T15-04-05-000Z")
	return filepath.Join(readerRoot(clis.ChatReaderPi), piSlug(targetCwd), stamp+"_"+newID+".jsonl")
}

func (w piWriter) WriteNative(b Bundle, newID, targetCwd string, now time.Time) (string, error) {
	return w.CloneNativeFile(filepath.Join(b.NativeDir, "session.jsonl"), newID, targetCwd, now)
}

func (piWriter) CloneNativeFile(srcPath, newID, targetCwd string, now time.Time) (string, error) {
	raw, err := readRegularBounded(srcPath, MaxTranscriptBytes)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	first := true
	forEachLine(raw, func(line []byte) {
		if first {
			first = false
			var rec map[string]any
			if json.Unmarshal(line, &rec) == nil && rec["type"] == "session" {
				rec["id"] = newID
				rec["cwd"] = targetCwd
				if encoded, err := json.Marshal(rec); err == nil {
					out.Write(encoded)
					out.WriteByte('\n')
					return
				}
			}
		}
		out.Write(line)
		out.WriteByte('\n')
	})
	dst := piSessionPath(newID, targetCwd, now)
	if err := writeExclusiveSession(dst, out.Bytes(), 0o755, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

func (piWriter) WriteCanonical(b Bundle, newID, targetCwd string, now time.Time) (string, error) {
	var out bytes.Buffer
	nowStr := now.UTC().Format(time.RFC3339)
	header := map[string]any{
		"type":      "session",
		"version":   3,
		"id":        newID,
		"timestamp": nowStr,
		"cwd":       targetCwd,
	}
	if err := writeJSONLine(&out, header); err != nil {
		return "", err
	}
	var prevID any
	for _, msg := range flattenCanonicalMessages(b, now) {
		msgID, err := newUUIDv4()
		if err != nil {
			return "", err
		}
		entryID := msgID[:8]
		rec := map[string]any{
			"type":      "message",
			"id":        entryID,
			"parentId":  prevID,
			"timestamp": msg.Ts,
			"message": map[string]any{
				"role":    msg.Role,
				"content": []map[string]any{{"type": "text", "text": msg.Text}},
			},
		}
		if err := writeJSONLine(&out, rec); err != nil {
			return "", err
		}
		prevID = entryID
	}
	dst := piSessionPath(newID, targetCwd, now)
	if err := writeExclusiveSession(dst, out.Bytes(), 0o755, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

// --- copilot ---

type copilotWriter struct{}

func copilotSessionDir(newID string) string {
	return filepath.Join(copilotSessionsDir(readerRoot(clis.ChatReaderCopilot)), newID)
}

func (w copilotWriter) WriteNative(b Bundle, newID, targetCwd string, now time.Time) (string, error) {
	return w.CloneNativeFile(filepath.Join(b.NativeDir, "events.jsonl"), newID, targetCwd, now)
}

func (copilotWriter) CloneNativeFile(srcPath, newID, targetCwd string, now time.Time) (string, error) {
	raw, err := readRegularBounded(srcPath, MaxTranscriptBytes)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	forEachLine(raw, func(line []byte) {
		var rec map[string]any
		if json.Unmarshal(line, &rec) == nil && rec["type"] == "session.start" {
			data, ok := rec["data"].(map[string]any)
			if !ok {
				data = map[string]any{}
			}
			data["sessionId"] = newID
			ctx, ok := data["context"].(map[string]any)
			if !ok {
				ctx = map[string]any{}
			}
			ctx["cwd"] = targetCwd
			data["context"] = ctx
			rec["data"] = data
			if encoded, err := json.Marshal(rec); err == nil {
				out.Write(encoded)
				out.WriteByte('\n')
				return
			}
		}
		out.Write(line)
		out.WriteByte('\n')
	})
	return writeCopilotBundle(newID, targetCwd, now, out.Bytes())
}

func (copilotWriter) WriteCanonical(b Bundle, newID, targetCwd string, now time.Time) (string, error) {
	var out bytes.Buffer
	nowStr := now.UTC().Format(time.RFC3339)
	start := map[string]any{
		"type":      "session.start",
		"timestamp": nowStr,
		"data": map[string]any{
			"sessionId": newID,
			"context":   map[string]any{"cwd": targetCwd},
		},
	}
	if err := writeJSONLine(&out, start); err != nil {
		return "", err
	}
	for _, msg := range flattenCanonicalMessages(b, now) {
		evType := "user.message"
		if msg.Role == RoleAssistant {
			evType = "assistant.message"
		}
		rec := map[string]any{
			"type":      evType,
			"timestamp": msg.Ts,
			"data":      map[string]any{"content": msg.Text},
		}
		if err := writeJSONLine(&out, rec); err != nil {
			return "", err
		}
	}
	return writeCopilotBundle(newID, targetCwd, now, out.Bytes())
}

type copilotWorkspace struct {
	ID        string `yaml:"id"`
	Cwd       string `yaml:"cwd"`
	CreatedAt string `yaml:"created_at"`
	UpdatedAt string `yaml:"updated_at"`
}

func writeCopilotBundle(newID, targetCwd string, now time.Time, eventsData []byte) (string, error) {
	dir := copilotSessionDir(newID)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("copilot session dir %s already exists", dir)
		}
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(dir)
		}
	}()
	eventsPath := filepath.Join(dir, "events.jsonl")
	if err := writeExclusiveSession(eventsPath, eventsData, 0o755, 0o600); err != nil {
		return "", err
	}
	nowStr := now.UTC().Format(time.RFC3339)
	wsBytes, err := yaml.Marshal(copilotWorkspace{
		ID:        newID,
		Cwd:       targetCwd,
		CreatedAt: nowStr,
		UpdatedAt: nowStr,
	})
	if err != nil {
		return "", err
	}
	wsPath := filepath.Join(dir, "workspace.yaml")
	f, err := os.OpenFile(wsPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(wsBytes); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	cleanup = false
	return eventsPath, nil
}

func writeJSONLine(out *bytes.Buffer, v any) error {
	encoded, err := json.Marshal(v)
	if err != nil {
		return err
	}
	out.Write(encoded)
	out.WriteByte('\n')
	return nil
}
