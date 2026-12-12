package chats

// claudeSyntheticModel is the placeholder model Claude Code records on
// messages it wrote itself.
const claudeSyntheticModel = "<synthetic>"

type claudeStatsLine struct {
	Type          string `json:"type"`
	Subtype       string `json:"subtype"`
	IsSidechain   bool   `json:"isSidechain"`
	Timestamp     string `json:"timestamp"`
	Effort        string `json:"effort"`
	PerTurnEffort string `json:"perTurnEffort"`
	Message       struct {
		Model string `json:"model"`
		Usage *struct {
			Input         int `json:"input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
			CacheCreation int `json:"cache_creation_input_tokens"`
			Output        int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// parseClaudeStats reads a project transcript: the latest main-chain assistant
// entry with usage, unless a compaction boundary came after it. Subagent
// (sidechain) turns measure another conversation and are skipped.
func parseClaudeStats(data []byte) (measurement, bool) {
	var m measurement
	var have bool
	forEachLine(data, func(line []byte) {
		var l claudeStatsLine
		if !decodeLine(line, &l) {
			return
		}
		switch {
		case l.Type == "summary", l.Type == "system" && l.Subtype == "compact_boundary":
			have = false
		case l.Type == "assistant" && !l.IsSidechain && l.Message.Usage != nil:
			u := l.Message.Usage
			used := u.Input + u.CacheRead + u.CacheCreation + u.Output
			if used <= 0 {
				return
			}
			model := l.Message.Model
			if model == claudeSyntheticModel {
				model = ""
			}
			effort := l.Effort
			if effort == "" {
				effort = l.PerTurnEffort
			}
			m = measurement{Model: model, Effort: effort, Used: used, Output: intPtr(u.Output), ObservedAt: parseTime(l.Timestamp)}
			have = true
		}
	})
	return m, have
}
