package chats

type kimiStatsLine struct {
	Type           string  `json:"type"`
	Time           float64 `json:"time"`
	Model          string  `json:"model"`
	ThinkingEffort string  `json:"thinkingEffort"`
	UsageScope     string  `json:"usageScope"`
	Tokens         int     `json:"tokens"`
	Usage          struct {
		InputOther         int `json:"inputOther"`
		InputCacheRead     int `json:"inputCacheRead"`
		InputCacheCreation int `json:"inputCacheCreation"`
		Output             int `json:"output"`
	} `json:"usage"`
}

// parseKimiStats reads a wire log: the latest turn-scope usage.record. Its
// tps is the output over the time since the latest turn.prompt or
// tools.settled; a later token_counting measurement of the same turn replaces
// only the used count and the time.
func parseKimiStats(data []byte) (measurement, bool) {
	var m measurement
	var have bool
	var start float64 // time of the latest turn.prompt or tools.settled, ms
	var effort string
	forEachLine(data, func(line []byte) {
		var l kimiStatsLine
		if !decodeLine(line, &l) {
			return
		}
		switch l.Type {
		case "profile.bind":
			if l.ThinkingEffort != "" {
				effort = l.ThinkingEffort
			}
		case "turn.prompt", "tools.settled":
			start = l.Time
		case "usage.record":
			if l.UsageScope != "" && l.UsageScope != "turn" {
				return
			}
			u := l.Usage
			used := u.InputOther + u.InputCacheRead + u.InputCacheCreation + u.Output
			if used <= 0 {
				return
			}
			m = measurement{Model: l.Model, Effort: effort, Used: used, Output: intPtr(u.Output), ObservedAt: epochMillis(l.Time)}
			if start > 0 && l.Time > start {
				m.TPS = tokensPerSecond(u.Output, (l.Time-start)/1000)
			}
			have, start = true, 0
		case "token_counting.turn_recorded", "token_counting.measured":
			if have && l.Tokens > 0 {
				m.Used, m.ObservedAt = l.Tokens, epochMillis(l.Time)
			}
		}
	})
	return m, have
}
