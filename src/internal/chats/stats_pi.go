package chats

import "strings"

type piStatsLine struct {
	Type          string `json:"type"`
	Timestamp     string `json:"timestamp"`
	ThinkingLevel string `json:"thinkingLevel"`
	Message       struct {
		Role          string  `json:"role"`
		Provider      string  `json:"provider"`
		Model         string  `json:"model"`
		ThinkingLevel string  `json:"thinkingLevel"`
		DurationMs    float64 `json:"durationMs"`
		Usage         *struct {
			Input       int `json:"input"`
			Output      int `json:"output"`
			CacheRead   int `json:"cacheRead"`
			CacheWrite  int `json:"cacheWrite"`
			TotalTokens int `json:"totalTokens"`
		} `json:"usage"`
	} `json:"message"`
}

// parsePiStats reads a session: the latest assistant message with usage,
// unless a compaction or a model change came after it. pi's reasoning count
// sits inside its output count (totalTokens agrees), so output is not added to.
func parsePiStats(data []byte) (measurement, bool) {
	var m measurement
	var have bool
	var thinkingLevel string
	forEachLine(data, func(line []byte) {
		var l piStatsLine
		if !decodeLine(line, &l) {
			return
		}
		switch {
		case l.Type == "thinking_level_change":
			if l.ThinkingLevel != "" {
				thinkingLevel = l.ThinkingLevel
			}
		case l.Type == "compaction", l.Type == "model_change":
			have = false
		case l.Type == "message" && l.Message.Role == "assistant" && l.Message.Usage != nil:
			u := l.Message.Usage
			used := u.TotalTokens
			if used <= 0 {
				used = u.Input + u.CacheRead + u.CacheWrite + u.Output
			}
			if used <= 0 {
				return
			}
			effort := l.Message.ThinkingLevel
			if effort == "" {
				effort = thinkingLevel
			}
			m = measurement{
				Model:      piModel(l.Message.Provider, l.Message.Model),
				Effort:     effort,
				Used:       used,
				Output:     intPtr(u.Output),
				TPS:        tokensPerSecond(u.Output, l.Message.DurationMs/1000),
				ObservedAt: parseTime(l.Timestamp),
			}
			have = true
		}
	})
	return m, have
}

// piModel qualifies a bare model id with its provider, the form `pi
// --list-models` and gig's model cache use.
func piModel(provider, model string) string {
	if model == "" || provider == "" || strings.Contains(model, "/") {
		return model
	}
	return provider + "/" + model
}
