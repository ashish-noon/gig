package chats

import (
	"encoding/json"
	"slices"
)

// codexResetEvents are the event_msg payload types that end the window a
// token_count measured: a new turn, a compaction or a rollback.
var codexResetEvents = []string{"turn_started", "task_started", "context_compacted", "thread_rolled_back"}

type codexLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexTokenUsage struct {
	TotalTokens           int `json:"total_tokens"`
	OutputTokens          int `json:"output_tokens"`
	ReasoningOutputTokens int `json:"reasoning_output_tokens"`
}

type codexPayload struct {
	Type   string `json:"type"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Info   *struct {
		Last               codexTokenUsage `json:"last_token_usage"`
		Total              codexTokenUsage `json:"total_token_usage"`
		ModelContextWindow int             `json:"model_context_window"`
	} `json:"info"`
}

// codexScan is the running state of one pass over a rollout.
type codexScan struct {
	m       measurement
	have    bool // a token_count was accepted
	invalid bool // something ended its window since
	model   string
	effort  string
	lastSum int // the cumulative total of the accepted token_count
}

// parseCodexStats reads a rollout: the latest token_count, in the model of the
// latest turn_context, unless a model switch, a new turn, a compaction or a
// rollback came after it. A token_count whose cumulative total did not advance
// is a replay and neither refreshes nor revives the reading.
func parseCodexStats(data []byte) (measurement, bool) {
	var scan codexScan
	forEachLine(data, func(line []byte) {
		var l codexLine
		if !decodeLine(line, &l) {
			return
		}
		var p codexPayload
		if len(l.Payload) > 0 {
			_ = json.Unmarshal(l.Payload, &p) // a payload of another shape reads as empty
		}
		scan.consume(l, p)
	})
	return scan.m, scan.have && !scan.invalid
}

func (s *codexScan) consume(l codexLine, p codexPayload) {
	switch {
	case l.Type == "turn_context":
		if p.Model != "" && s.model != "" && p.Model != s.model && s.have {
			s.invalid = true
		}
		if p.Model != "" {
			s.model = p.Model
		}
		if p.Effort != "" {
			s.effort = p.Effort
		}
	case l.Type == "compacted":
		s.invalid = true
	case l.Type == "event_msg" && slices.Contains(codexResetEvents, p.Type):
		s.invalid = true
	case l.Type == "event_msg" && p.Type == "token_count":
		s.tokenCount(l, p)
	}
}

func (s *codexScan) tokenCount(l codexLine, p codexPayload) {
	if p.Info == nil || p.Info.Last.TotalTokens <= 0 {
		return
	}
	sum := p.Info.Total.TotalTokens
	if s.have && sum > 0 && sum == s.lastSum {
		return // a replayed event
	}
	out := p.Info.Last.OutputTokens + p.Info.Last.ReasoningOutputTokens
	s.m = measurement{
		Model:      s.model,
		Effort:     s.effort,
		Used:       p.Info.Last.TotalTokens,
		Capacity:   max(p.Info.ModelContextWindow, 0),
		Output:     intPtr(out),
		ObservedAt: parseTime(l.Timestamp),
	}
	s.have, s.invalid, s.lastSum = true, false, sum
}
