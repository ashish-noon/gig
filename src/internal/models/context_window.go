package models

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/sahil87/gig/internal/clis"
)

var releasePatterns = []*regexp.Regexp{
	regexp.MustCompile(`^(claude-[a-z]+)-([0-9]{1,2})(?:[-.]([0-9]{1,2}))?((?:-[a-z]+)*)$`),
	regexp.MustCompile(`^(gpt|gemini)-([0-9]{1,2})(?:\.([0-9]{1,2}))?((?:-[a-z]+)*)$`),
	regexp.MustCompile(`^(kimi-k)([0-9]{1,2})(?:\.([0-9]{1,2}))?((?:-[a-z]+)*)$`),
}

type release struct {
	line    string
	version int
}

func parseRelease(id string) (release, bool) {
	for _, pattern := range releasePatterns {
		match := pattern.FindStringSubmatch(id)
		if match != nil {
			major, _ := strconv.Atoi(match[2])
			minor, _ := strconv.Atoi(match[3])
			return release{line: match[1] + match[4], version: major*100 + minor}, true
		}
	}
	return release{}, false
}

var documentedWindows = map[string]int{
	"claude-fable-5": 1000000, "claude-fable-5-2": 1000000,
	"claude-mythos-5": 1000000,
	"claude-opus-4-5": 200000, "claude-opus-4-6": 1000000,
	"claude-sonnet-4-5": 200000, "claude-sonnet-4-6": 1000000,
	"claude-haiku-4-5": 200000, "claude-haiku-5-5": 1000000,
}

func ContextWindowFor(def *clis.Definition, model string) (*int, string) {
	if model == "" {
		return nil, ""
	}
	entry := knownEntry(def)
	if entry == nil {
		return resolveCapacity(model, nil, nil)
	}
	return resolveCapacity(model, entry.Models, entry.ContextWindows)
}

func resolveCapacity(model string, rows []Row, catalog map[string]int) (*int, string) {
	for _, row := range rows {
		if row.ID == model && row.ContextWindow != nil && *row.ContextWindow > 0 {
			return row.ContextWindow, "catalog"
		}
	}
	id := path.Base(strings.ToLower(model))
	if capacity := catalog[id]; capacity > 0 {
		return &capacity, "catalog"
	}
	if capacity := documentedWindows[id]; capacity > 0 {
		return &capacity, "catalog"
	}
	target, versioned := parseRelease(id)
	if versioned {
		if nearest := predecessorWindow(target, path.Dir(strings.ToLower(model)), rows, catalog); nearest > 0 {
			return &nearest, "inferred"
		}
	}
	var capacity int
	switch {
	case strings.HasPrefix(target.line, "gemini"):
		capacity = 1000000
	case strings.HasPrefix(target.line, "gpt"):
		capacity = 258400
	case id == "kimi-for-coding" || strings.HasPrefix(target.line, "kimi-k"):
		capacity = 262144
	default:
		return nil, ""
	}
	return &capacity, "inferred"
}

func predecessorWindow(target release, provider string, rows []Row, catalog map[string]int) int {
	bestVersion, bestCapacity := -1, 0
	consider := func(candidate string, capacity int) {
		previous, valid := parseRelease(candidate)
		if valid && capacity > 0 && previous.line == target.line && previous.version <= target.version && previous.version > bestVersion {
			bestVersion, bestCapacity = previous.version, capacity
		}
	}
	for _, row := range rows {
		candidate := strings.ToLower(row.ID)
		if row.ContextWindow != nil && path.Dir(candidate) == provider {
			consider(path.Base(candidate), *row.ContextWindow)
		}
	}
	for candidate, capacity := range catalog {
		consider(candidate, capacity)
	}
	for candidate, capacity := range documentedWindows {
		consider(candidate, capacity)
	}
	return bestCapacity
}
