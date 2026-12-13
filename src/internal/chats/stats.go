package chats

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

// statsTailLimit bounds how much of a chat file the stats readers look at: the
// last 2 MiB, which always holds the latest turn's usage record.
const statsTailLimit = 2 << 20

// statsExport names the parser for an exported chat (opencode), which has no
// file reader of its own.
const statsExport = "export"

// ErrNoMeasurement is the sentinel for a located chat that holds no valid
// current-window usage measurement: no assistant turn yet, or the last event
// was a compaction, rollback or model change with no turn after it.
var ErrNoMeasurement = errors.New("no current-window usage measurement yet")

// Stats is the `gig chat stats` result: the context window the latest turn of
// a chat occupied. It carries numbers, a model id, an effort level and a
// timestamp, never conversation text (Constitution X).
type Stats struct {
	Chat           string   `json:"chat"`
	CLI            string   `json:"cli"`
	ID             string   `json:"id"`
	Model          *string  `json:"model"`
	Effort         *string  `json:"effort"`
	UsedTokens     int      `json:"used_tokens"`
	CapacityTokens *int     `json:"capacity_tokens"`
	CapacitySource *string  `json:"capacity_source"`
	OutputTokens   *int     `json:"output_tokens"`
	TPS            *float64 `json:"tps"`
	ObservedAt     string   `json:"observed_at"`
}

// measurement is what a per-CLI parser extracts from a transcript. A zero
// Capacity means the transcript reported none; a zero ObservedAt means it
// carried no usable timestamp.
type measurement struct {
	Model      string
	Effort     string
	Used       int
	Capacity   int
	Output     *int
	TPS        *float64
	ObservedAt time.Time
}

// statsParser reads the latest valid measurement out of a transcript's bytes.
type statsParser func(data []byte) (measurement, bool)

// statsParsers are keyed by the definition's chat.locate.reader, or
// statsExport for a chat located by export.
var statsParsers = map[string]statsParser{
	clis.ChatReaderAgy:     parseGoogleStats,
	clis.ChatReaderClaude:  parseClaudeStats,
	clis.ChatReaderCodex:   parseCodexStats,
	clis.ChatReaderCopilot: parseCopilotStats,
	clis.ChatReaderGemini:  parseGoogleStats,
	clis.ChatReaderKimi:    parseKimiStats,
	clis.ChatReaderPi:      parsePiStats,
	statsExport:            parseOpencodeStats,
}

func parseStats(reader string, data []byte) (measurement, error) {
	parse, ok := statsParsers[reader]
	if !ok {
		return measurement{}, fmt.Errorf("gig cannot read statistics from %q chats", reader)
	}
	m, ok := parse(data)
	if !ok {
		return measurement{}, ErrNoMeasurement
	}
	return m, nil
}

// CapacityFunc resolves a model's context window from gig's model metadata, nil
// when it is not known. The caller supplies it: only the models command reads
// the model cache and discovery, so this package does not import them.
type CapacityFunc func(def *clis.Definition, model string) (*int, string)

// ReadStats locates a chat, as Locate does, and reports its latest usage
// measurement. The capacity is the transcript's own when it reports one, else
// the model's from capacity (which may be nil), else nil.
func ReadStats(def *clis.Definition, id string, capacity CapacityFunc) (Stats, error) {
	p, err := Locate(def, id)
	if err != nil {
		return Stats{}, err
	}
	reader := def.Chat.Locate.Reader
	if p.Kind == KindExport {
		reader = statsExport
	}
	data, err := readStatsFile(p)
	if err != nil {
		return Stats{}, fmt.Errorf("chat %s: cannot read it: %w", p.Chat, err)
	}
	m, err := parseStats(reader, data)
	if err != nil {
		return Stats{}, fmt.Errorf("chat %s: %w", p.Chat, err)
	}
	return buildStats(def, p, m, capacity), nil
}

// readStatsFile reads what the parser needs: the bounded tail of a chat file,
// or the whole of an export (already bounded when it was written).
func readStatsFile(p Path) ([]byte, error) {
	if p.Kind == KindExport {
		f, err := openRegularFile(p.Path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(f)
	}
	return readStatsTail(p.Path, statsTailLimit)
}

// readStatsTail returns the last limit bytes of a regular file, starting at a
// line boundary: when the cut falls inside a line, that partial line is
// dropped.
func readStatsTail(path string, limit int64) ([]byte, error) {
	f, err := openRegularFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := max(info.Size()-limit, 0)
	data, err := io.ReadAll(io.NewSectionReader(f, start, info.Size()-start))
	if err != nil || start == 0 {
		return data, err
	}
	var prev [1]byte
	if _, err := f.ReadAt(prev[:], start-1); err != nil {
		return nil, err
	}
	if prev[0] == '\n' {
		return data, nil // the cut fell on a line boundary
	}
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return data[i+1:], nil
	}
	return nil, nil
}

func buildStats(def *clis.Definition, p Path, m measurement, capacity CapacityFunc) Stats {
	s := Stats{
		Chat:         p.Chat,
		CLI:          p.CLI,
		ID:           p.ID,
		UsedTokens:   m.Used,
		OutputTokens: m.Output,
		TPS:          m.TPS,
	}
	if m.Model != "" {
		s.Model = ptr(m.Model)
	}
	if m.Effort != "" {
		s.Effort = ptr(m.Effort)
	}
	switch {
	case m.Capacity > 0:
		s.CapacityTokens = &m.Capacity
		s.CapacitySource = ptr("reported")
	case m.Model != "" && capacity != nil:
		tokens, source := capacity(def, m.Model)
		if tokens != nil {
			s.CapacityTokens = tokens
			s.CapacitySource = ptr(source)
		}
	}
	observed := m.ObservedAt
	if observed.IsZero() {
		// A transcript with no usable timestamp is dated by its file.
		if info, err := os.Stat(p.Path); err == nil {
			observed = info.ModTime()
		}
	}
	s.ObservedAt = observed.UTC().Format(time.RFC3339)
	return s
}

// forEachLine calls fn with each non-empty line of data.
func forEachLine(data []byte, fn func(line []byte)) {
	for len(data) > 0 {
		line := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			fn(line)
		}
	}
}

// decodeLine unmarshals one JSONL record into v, reporting whether it parsed.
// The shapes passed in name only numeric, model and timestamp fields, so no
// conversation text is ever copied out of a line.
func decodeLine(line []byte, v any) bool {
	return json.Unmarshal(line, v) == nil
}

// round1 rounds to one decimal place.
func round1(v float64) float64 { return math.Round(v*10) / 10 }

// tokensPerSecond is out tokens over seconds, rounded to one decimal; nil when
// either is not positive or the rate rounds to nothing.
func tokensPerSecond(out int, seconds float64) *float64 {
	if out <= 0 || seconds <= 0 {
		return nil
	}
	v := round1(float64(out) / seconds)
	if v <= 0 {
		return nil
	}
	return &v
}

// parseTime reads an RFC 3339 timestamp; zero when it is not one.
func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// epochMillis converts epoch milliseconds to a time; zero for a non-positive value.
func epochMillis(ms float64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms))
}

func intPtr(v int) *int { return &v }
