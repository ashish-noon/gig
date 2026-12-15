package chats

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

func formatTS(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func parseJSONMaybe(s string) any {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return map[string]any{}
	}
	var v any
	if json.Unmarshal([]byte(trimmed), &v) == nil {
		return v
	}
	return s
}

func extractTextContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, b := range blocks {
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return string(raw)
}

// --- claude ---

type claudeExportLine struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Timestamp   string `json:"timestamp"`
	Cwd         string `json:"cwd"`
	Message     struct {
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type claudeContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     any             `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

func parseClaudeExport(_, _ string, data []byte) (parsedChat, error) {
	out := parsedChat{Native: []NativeFile{{RelPath: "session.jsonl", Data: data}}}
	toolNames := map[string]string{}
	forEachLine(data, func(line []byte) {
		var l claudeExportLine
		if json.Unmarshal(line, &l) != nil || l.IsSidechain {
			return
		}
		if out.Cwd == "" && l.Cwd != "" {
			out.Cwd = l.Cwd
		}
		if l.Type != "user" && l.Type != "assistant" {
			return
		}
		role := l.Type
		if l.Message.Role == RoleUser || l.Message.Role == RoleAssistant {
			role = l.Message.Role
		}
		model := l.Message.Model
		if model == claudeSyntheticModel {
			model = ""
		}
		if model != "" {
			out.Model = model
		}
		parts := parseClaudeParts(l.Message.Content, toolNames)
		if len(parts) == 0 {
			return
		}
		out.Turns = append(out.Turns, Turn{
			Ts:    formatTS(parseTime(l.Timestamp)),
			Role:  role,
			Model: model,
			Parts: parts,
		})
	})
	return out, nil
}

func parseClaudeParts(raw json.RawMessage, toolNames map[string]string) []Part {
	if len(raw) == 0 {
		return nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if text == "" {
			return nil
		}
		return []Part{{Type: PartTypeText, Text: text}}
	}
	var blocks []claudeContentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	var parts []Part
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" {
				parts = append(parts, Part{Type: PartTypeText, Text: b.Text})
			}
		case "thinking":
			if b.Thinking != "" {
				parts = append(parts, Part{Type: PartTypeThinking, Text: b.Thinking})
			}
		case "tool_use":
			if b.ID != "" && b.Name != "" {
				toolNames[b.ID] = b.Name
			}
			parts = append(parts, Part{Type: PartTypeToolUse, ID: b.ID, Name: b.Name, Input: b.Input})
		case "tool_result":
			parts = append(parts, Part{
				Type:      PartTypeToolResult,
				ToolUseID: b.ToolUseID,
				Name:      toolNames[b.ToolUseID],
				Output:    extractTextContent(b.Content),
				IsError:   b.IsError,
			})
		}
	}
	return parts
}

// --- codex ---

type codexExportLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexExportPayload struct {
	Type      string          `json:"type"`
	Cwd       string          `json:"cwd"`
	Model     string          `json:"model"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	CallID    string          `json:"call_id"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Input     any             `json:"input"`
	Output    any             `json:"output"`
	IsError   bool            `json:"is_error"`
	Summary   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"summary"`
	Message string `json:"message"`
}

func parseCodexExport(_, _ string, data []byte) (parsedChat, error) {
	out := parsedChat{Native: []NativeFile{{RelPath: "session.jsonl", Data: data}}}
	toolNames := map[string]string{}
	var currentModel string
	forEachLine(data, func(line []byte) {
		var l codexExportLine
		if json.Unmarshal(line, &l) != nil {
			return
		}
		var p codexExportPayload
		if len(l.Payload) > 0 {
			_ = json.Unmarshal(l.Payload, &p)
		}
		if out.Cwd == "" && p.Cwd != "" {
			out.Cwd = p.Cwd
		}
		if l.Type == "turn_context" && p.Model != "" {
			currentModel = p.Model
			out.Model = p.Model
			return
		}
		if l.Type != "response_item" {
			return
		}
		ts := formatTS(parseTime(l.Timestamp))
		consumeCodexResponseItem(&out, p, ts, currentModel, toolNames)
	})
	return out, nil
}

func consumeCodexResponseItem(out *parsedChat, p codexExportPayload, ts, model string, toolNames map[string]string) {
	switch p.Type {
	case "message":
		text := extractTextContent(p.Content)
		if text == "" {
			return
		}
		role := p.Role
		if role != RoleUser && role != RoleAssistant {
			role = RoleSystem
		}
		turnModel := ""
		if role == RoleAssistant {
			turnModel = model
		}
		out.Turns = append(out.Turns, Turn{Ts: ts, Role: role, Model: turnModel, Parts: []Part{{Type: PartTypeText, Text: text}}})
	case "reasoning":
		var texts []string
		for _, s := range p.Summary {
			if s.Text != "" {
				texts = append(texts, s.Text)
			}
		}
		if len(texts) == 0 {
			if t := extractTextContent(p.Content); t != "" {
				texts = append(texts, t)
			}
		}
		if len(texts) > 0 {
			out.Turns = append(out.Turns, Turn{
				Ts: ts, Role: RoleAssistant, Model: model,
				Parts: []Part{{Type: PartTypeThinking, Text: strings.Join(texts, "\n")}},
			})
		}
	case "function_call", "custom_tool_call":
		callID := p.CallID
		if callID == "" {
			callID = p.ID
		}
		if callID != "" && p.Name != "" {
			toolNames[callID] = p.Name
		}
		input := p.Input
		if input == nil && p.Arguments != "" {
			input = parseJSONMaybe(p.Arguments)
		}
		out.Turns = append(out.Turns, Turn{
			Ts: ts, Role: RoleAssistant, Model: model,
			Parts: []Part{{Type: PartTypeToolUse, ID: callID, Name: p.Name, Input: input}},
		})
	case "function_call_output", "custom_tool_call_output":
		callID := p.CallID
		if callID == "" {
			callID = p.ID
		}
		out.Turns = append(out.Turns, Turn{
			Ts: ts, Role: RoleUser,
			Parts: []Part{{
				Type:      PartTypeToolResult,
				ToolUseID: callID,
				Name:      toolNames[callID],
				Output:    p.Output,
				IsError:   p.IsError,
			}},
		})
	}
}

// --- pi ---

type piExportLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
	Provider  string `json:"provider"`
	ModelID   string `json:"modelId"`
	Summary   string `json:"summary"`
	Message   struct {
		Role       string          `json:"role"`
		Provider   string          `json:"provider"`
		Model      string          `json:"model"`
		Content    json.RawMessage `json:"content"`
		ToolCallID string          `json:"toolCallId"`
		ToolName   string          `json:"toolName"`
		IsError    bool            `json:"isError"`
	} `json:"message"`
}

type piContentBlock struct {
	Type      string `json:"type"`
	Text      string `json:"text"`
	Thinking  string `json:"thinking"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments any    `json:"arguments"`
}

func parsePiExport(_, _ string, data []byte) (parsedChat, error) {
	out := parsedChat{Native: []NativeFile{{RelPath: "session.jsonl", Data: data}}}
	forEachLine(data, func(line []byte) {
		var l piExportLine
		if json.Unmarshal(line, &l) != nil {
			return
		}
		ts := formatTS(parseTime(l.Timestamp))
		switch l.Type {
		case "session":
			if l.Cwd != "" {
				out.Cwd = l.Cwd
			}
		case "model_change":
			if m := piModel(l.Provider, l.ModelID); m != "" {
				out.Model = m
				out.Turns = append(out.Turns, Turn{
					Ts: ts, Role: RoleSystem,
					Parts: []Part{{Type: PartTypeText, Text: "Model changed to " + m}},
				})
			}
		case "compaction":
			if l.Summary != "" {
				out.Turns = append(out.Turns, Turn{
					Ts: ts, Role: RoleSystem,
					Parts: []Part{{Type: PartTypeText, Text: l.Summary}},
				})
			}
		case "message":
			consumePiMessage(&out, l, ts)
		}
	})
	return out, nil
}

func consumePiMessage(out *parsedChat, l piExportLine, ts string) {
	msg := l.Message
	switch msg.Role {
	case RoleUser:
		text := extractTextContent(msg.Content)
		if text != "" {
			out.Turns = append(out.Turns, Turn{Ts: ts, Role: RoleUser, Parts: []Part{{Type: PartTypeText, Text: text}}})
		}
	case "toolResult":
		out.Turns = append(out.Turns, Turn{
			Ts: ts, Role: RoleUser,
			Parts: []Part{{
				Type:      PartTypeToolResult,
				ToolUseID: msg.ToolCallID,
				Name:      msg.ToolName,
				Output:    extractTextContent(msg.Content),
				IsError:   msg.IsError,
			}},
		})
	case RoleAssistant:
		model := piModel(msg.Provider, msg.Model)
		if model != "" {
			out.Model = model
		}
		parts := parsePiAssistantParts(msg.Content)
		if len(parts) > 0 {
			out.Turns = append(out.Turns, Turn{Ts: ts, Role: RoleAssistant, Model: model, Parts: parts})
		}
	}
}

func parsePiAssistantParts(raw json.RawMessage) []Part {
	if text := ""; json.Unmarshal(raw, &text) == nil {
		if text == "" {
			return nil
		}
		return []Part{{Type: PartTypeText, Text: text}}
	}
	var blocks []piContentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	var parts []Part
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" {
				parts = append(parts, Part{Type: PartTypeText, Text: b.Text})
			}
		case "thinking":
			if b.Thinking != "" {
				parts = append(parts, Part{Type: PartTypeThinking, Text: b.Thinking})
			}
		case "toolCall":
			parts = append(parts, Part{Type: PartTypeToolUse, ID: b.ID, Name: b.Name, Input: b.Arguments})
		}
	}
	return parts
}

// --- copilot ---

type copilotExportLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Data      struct {
		Context struct {
			Cwd string `json:"cwd"`
		} `json:"context"`
		Content            string `json:"content"`
		TransformedContent string `json:"transformedContent"`
		ReasoningText      string `json:"reasoningText"`
		ToolRequests       []struct {
			ToolCallID string `json:"toolCallId"`
			Name       string `json:"name"`
			Arguments  any    `json:"arguments"`
		} `json:"toolRequests"`
		ToolCallID string `json:"toolCallId"`
		ToolName   string `json:"toolName"`
		Success    *bool  `json:"success"`
		Result     struct {
			Content string `json:"content"`
		} `json:"result"`
		Usage *struct {
			Model string `json:"model"`
		} `json:"usage"`
	} `json:"data"`
}

func parseCopilotExport(_, path string, data []byte) (parsedChat, error) {
	out := parsedChat{Native: []NativeFile{{RelPath: "events.jsonl", Data: data}}}
	wsPath := filepath.Join(filepath.Dir(path), "workspace.yaml")
	if wsBytes, err := readRegularBounded(wsPath, MaxSummaryBytes); err == nil {
		out.Native = append(out.Native, NativeFile{RelPath: "workspace.yaml", Data: wsBytes})
		if cwd := copilotWorkspaceCwd(wsPath); cwd != nil {
			out.Cwd = *cwd
		}
	}
	toolNames := map[string]string{}
	forEachLine(data, func(line []byte) {
		var l copilotExportLine
		if json.Unmarshal(line, &l) != nil {
			return
		}
		ts := formatTS(parseTime(l.Timestamp))
		switch l.Type {
		case "session.start":
			if out.Cwd == "" && l.Data.Context.Cwd != "" {
				out.Cwd = l.Data.Context.Cwd
			}
		case "session.usage_record":
			if l.Data.Usage != nil && l.Data.Usage.Model != "" {
				out.Model = l.Data.Usage.Model
			}
		case "user.message":
			text := l.Data.Content
			if text == "" {
				text = l.Data.TransformedContent
			}
			if text != "" {
				out.Turns = append(out.Turns, Turn{Ts: ts, Role: RoleUser, Parts: []Part{{Type: PartTypeText, Text: text}}})
			}
		case "assistant.message":
			var parts []Part
			if l.Data.ReasoningText != "" {
				parts = append(parts, Part{Type: PartTypeThinking, Text: l.Data.ReasoningText})
			}
			if l.Data.Content != "" {
				parts = append(parts, Part{Type: PartTypeText, Text: l.Data.Content})
			}
			for _, tr := range l.Data.ToolRequests {
				if tr.ToolCallID != "" && tr.Name != "" {
					toolNames[tr.ToolCallID] = tr.Name
				}
				parts = append(parts, Part{Type: PartTypeToolUse, ID: tr.ToolCallID, Name: tr.Name, Input: tr.Arguments})
			}
			if len(parts) > 0 {
				out.Turns = append(out.Turns, Turn{Ts: ts, Role: RoleAssistant, Parts: parts})
			}
		case "tool.execution_complete", "tool.result":
			name := l.Data.ToolName
			if name == "" {
				name = toolNames[l.Data.ToolCallID]
			}
			isErr := l.Data.Success != nil && !*l.Data.Success
			out.Turns = append(out.Turns, Turn{
				Ts: ts, Role: RoleUser,
				Parts: []Part{{
					Type:      PartTypeToolResult,
					ToolUseID: l.Data.ToolCallID,
					Name:      name,
					Output:    l.Data.Result.Content,
					IsError:   isErr,
				}},
			})
		}
	})
	return out, nil
}

// --- opencode ---

type opencodeExportDoc struct {
	Info struct {
		Directory string `json:"directory"`
		Cwd       string `json:"cwd"`
		Path      struct {
			Cwd string `json:"cwd"`
		} `json:"path"`
		opencodeBody
	} `json:"info"`
	Messages []struct {
		opencodeBody
		Info  *opencodeBody        `json:"info"`
		Parts []opencodeExportPart `json:"parts"`
	} `json:"messages"`
}

type opencodeExportPart struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	ID       string `json:"id"`
	CallID   string `json:"callID"`
	Tool     string `json:"tool"`
	ToolName string `json:"toolName"`
	Name     string `json:"name"`
	Input    any    `json:"input"`
	Output   any    `json:"output"`
	State    *struct {
		Status string `json:"status"`
		Input  any    `json:"input"`
		Output any    `json:"output"`
		Error  string `json:"error"`
	} `json:"state"`
}

func parseOpencodeExport(_, _ string, data []byte) (parsedChat, error) {
	var doc opencodeExportDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return parsedChat{}, err
	}
	cwd := doc.Info.Directory
	if cwd == "" {
		cwd = doc.Info.Cwd
	}
	if cwd == "" {
		cwd = doc.Info.Path.Cwd
	}
	out := parsedChat{
		Cwd:    cwd,
		Native: []NativeFile{{RelPath: "session.json", Data: data}},
	}
	for _, msg := range doc.Messages {
		body := msg.opencodeBody
		if msg.Info != nil {
			body = *msg.Info
		}
		role := body.Role
		if role == "" {
			role = body.Type
		}
		if role != RoleUser && role != RoleAssistant && role != RoleSystem {
			continue
		}
		model, _ := opencodeModelAndEffort(body, doc.Info.opencodeBody)
		if role == RoleAssistant && model != "" {
			out.Model = model
		}
		ts := formatTS(opencodeObserved(body, doc.Info.opencodeBody))
		var parts, toolResults []Part
		for _, p := range msg.Parts {
			switch p.Type {
			case "text":
				if p.Text != "" {
					parts = append(parts, Part{Type: PartTypeText, Text: p.Text})
				}
			case "reasoning":
				if p.Text != "" {
					parts = append(parts, Part{Type: PartTypeThinking, Text: p.Text})
				}
			case "tool", "tool-invocation":
				callID := p.CallID
				if callID == "" {
					callID = p.ID
				}
				name := p.Tool
				if name == "" {
					name = p.ToolName
				}
				if name == "" {
					name = p.Name
				}
				input, result, isErr := opencodeToolIO(p)
				parts = append(parts, Part{Type: PartTypeToolUse, ID: callID, Name: name, Input: input})
				if result != nil {
					toolResults = append(toolResults, Part{Type: PartTypeToolResult, ToolUseID: callID, Name: name, Output: result, IsError: isErr})
				}
			}
		}
		if len(parts) > 0 {
			turnModel := ""
			if role == RoleAssistant {
				turnModel = model
			}
			out.Turns = append(out.Turns, Turn{Ts: ts, Role: role, Model: turnModel, Parts: parts})
		}
		if len(toolResults) > 0 {
			out.Turns = append(out.Turns, Turn{Ts: ts, Role: RoleUser, Parts: toolResults})
		}
	}
	return out, nil
}

func opencodeToolIO(p opencodeExportPart) (input, output any, isErr bool) {
	if p.State == nil {
		return p.Input, p.Output, false
	}
	input = p.State.Input
	if input == nil {
		input = p.Input
	}
	if p.State.Status == "error" || p.State.Error != "" {
		if p.State.Error != "" {
			return input, p.State.Error, true
		}
		return input, p.State.Output, true
	}
	return input, p.State.Output, false
}

// --- kimi ---

type kimiExportLine struct {
	Type       string  `json:"type"`
	Time       float64 `json:"time"`
	Model      string  `json:"model"`
	Prompt     string  `json:"prompt"`
	Text       string  `json:"text"`
	Content    string  `json:"content"`
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Arguments  string  `json:"arguments"`
	Input      any     `json:"input"`
	ToolCallID string  `json:"tool_call_id"`
	Output     any     `json:"output"`
	IsError    bool    `json:"is_error"`
	Payload    *struct {
		Type      string `json:"type"`
		Think     string `json:"think"`
		Text      string `json:"text"`
		UserInput string `json:"user_input"`
	} `json:"payload"`
	ReturnValue *struct {
		Output  any  `json:"output"`
		IsError bool `json:"is_error"`
	} `json:"return_value"`
}

func parseKimiExport(id, _ string, data []byte) (parsedChat, error) {
	out := parsedChat{Native: []NativeFile{{RelPath: "wire.jsonl", Data: data}}}
	for _, rec := range kimiIndex(readerRoot(clis.ChatReaderKimi)) {
		if rec.SessionID == id && rec.WorkDir != "" {
			out.Cwd = rec.WorkDir
			break
		}
	}
	toolNames := map[string]string{}
	forEachLine(data, func(line []byte) {
		var l kimiExportLine
		if json.Unmarshal(line, &l) != nil {
			return
		}
		ts := formatTS(epochMillis(l.Time))
		if l.Type == "usage.record" && l.Model != "" {
			out.Model = l.Model
			return
		}
		consumeKimiEvent(&out, l, ts, toolNames)
	})
	return out, nil
}

func consumeKimiEvent(out *parsedChat, l kimiExportLine, ts string, toolNames map[string]string) {
	switch l.Type {
	case "turn.prompt", "TurnBegin", "user_message":
		text := l.Prompt
		if text == "" && l.Payload != nil {
			text = l.Payload.UserInput
		}
		if text == "" {
			text = l.Content
		}
		if text == "" {
			text = l.Text
		}
		if text != "" {
			out.Turns = append(out.Turns, Turn{Ts: ts, Role: RoleUser, Parts: []Part{{Type: PartTypeText, Text: text}}})
		}
	case "ContentPart":
		if l.Payload == nil {
			return
		}
		if l.Payload.Type == "think" && l.Payload.Think != "" {
			appendOrJoinTurn(out, RoleAssistant, ts, "", Part{Type: PartTypeThinking, Text: l.Payload.Think})
		} else if l.Payload.Text != "" {
			appendOrJoinTurn(out, RoleAssistant, ts, "", Part{Type: PartTypeText, Text: l.Payload.Text})
		}
	case "ToolCall", "tool.call":
		if l.ID != "" && l.Name != "" {
			toolNames[l.ID] = l.Name
		}
		input := l.Input
		if input == nil && l.Arguments != "" {
			input = parseJSONMaybe(l.Arguments)
		}
		appendOrJoinTurn(out, RoleAssistant, ts, "", Part{Type: PartTypeToolUse, ID: l.ID, Name: l.Name, Input: input})
	case "ToolResult", "tool.result":
		output := l.Output
		isErr := l.IsError
		if l.ReturnValue != nil {
			output = l.ReturnValue.Output
			isErr = l.ReturnValue.IsError
		}
		out.Turns = append(out.Turns, Turn{
			Ts: ts, Role: RoleUser,
			Parts: []Part{{Type: PartTypeToolResult, ToolUseID: l.ToolCallID, Name: toolNames[l.ToolCallID], Output: output, IsError: isErr}},
		})
	}
}

func appendOrJoinTurn(out *parsedChat, role, ts, model string, part Part) {
	n := len(out.Turns)
	if n > 0 && out.Turns[n-1].Role == role {
		out.Turns[n-1].Parts = append(out.Turns[n-1].Parts, part)
		if model != "" {
			out.Turns[n-1].Model = model
		}
		return
	}
	out.Turns = append(out.Turns, Turn{Ts: ts, Role: role, Model: model, Parts: []Part{part}})
}

// --- agy ---

type agyExportLine struct {
	Type       string `json:"type"`
	CreatedAt  string `json:"created_at"`
	Timestamp  string `json:"timestamp"`
	Cwd        string `json:"cwd"`
	Model      string `json:"model"`
	Text       string `json:"text"`
	Content    string `json:"content"`
	Thought    string `json:"thought"`
	Thinking   string `json:"thinking"`
	Response   string `json:"response"`
	ToolCallID string `json:"tool_call_id"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Output     any    `json:"output"`
	IsError    bool   `json:"is_error"`
	ToolCalls  []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Args      any    `json:"args"`
		Input     any    `json:"input"`
		Arguments any    `json:"arguments"`
	} `json:"tool_calls"`
}

func parseAgyExport(_, _ string, data []byte) (parsedChat, error) {
	out := parsedChat{Native: []NativeFile{{RelPath: "transcript.jsonl", Data: data}}}
	toolNames := map[string]string{}
	forEachLine(data, func(line []byte) {
		var l agyExportLine
		if json.Unmarshal(line, &l) != nil {
			return
		}
		if out.Cwd == "" && l.Cwd != "" {
			out.Cwd = l.Cwd
		}
		ts := l.CreatedAt
		if ts == "" {
			ts = l.Timestamp
		}
		ts = formatTS(parseTime(ts))
		switch l.Type {
		case "USER_INPUT", "user_input":
			text := l.Text
			if text == "" {
				text = l.Content
			}
			if text != "" {
				out.Turns = append(out.Turns, Turn{Ts: ts, Role: RoleUser, Parts: []Part{{Type: PartTypeText, Text: text}}})
			}
		case googlePlannerResponse:
			model, _ := splitAgyModelEffort(l.Model)
			if model != "" {
				out.Model = model
			}
			var parts []Part
			thinking := l.Thought
			if thinking == "" {
				thinking = l.Thinking
			}
			if thinking != "" {
				parts = append(parts, Part{Type: PartTypeThinking, Text: thinking})
			}
			resp := l.Response
			if resp == "" {
				resp = l.Content
			}
			if resp == "" {
				resp = l.Text
			}
			if resp != "" {
				parts = append(parts, Part{Type: PartTypeText, Text: resp})
			}
			for _, tc := range l.ToolCalls {
				if tc.ID != "" && tc.Name != "" {
					toolNames[tc.ID] = tc.Name
				}
				in := tc.Args
				if in == nil {
					in = tc.Input
				}
				if in == nil {
					in = tc.Arguments
				}
				parts = append(parts, Part{Type: PartTypeToolUse, ID: tc.ID, Name: tc.Name, Input: in})
			}
			if len(parts) > 0 {
				out.Turns = append(out.Turns, Turn{Ts: ts, Role: RoleAssistant, Model: model, Parts: parts})
			}
		case "TOOL_RESPONSE", "tool_response":
			callID := l.ToolCallID
			if callID == "" {
				callID = l.ID
			}
			name := l.Name
			if name == "" {
				name = toolNames[callID]
			}
			output := l.Output
			if output == nil && l.Response != "" {
				output = l.Response
			}
			out.Turns = append(out.Turns, Turn{
				Ts: ts, Role: RoleUser,
				Parts: []Part{{Type: PartTypeToolResult, ToolUseID: callID, Name: name, Output: output, IsError: l.IsError}},
			})
		}
	})
	return out, nil
}
