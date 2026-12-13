package models

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type claudeCatalogConfig struct {
	ID     string `json:"id"`
	Models []struct {
		ID      string `json:"id"`
		Runtime struct {
			MaxInputTokens int `json:"max_input_tokens"`
		} `json:"runtime"`
	} `json:"models"`
	Aliases map[string]struct {
		Default     string            `json:"default"`
		PerProvider map[string]string `json:"per_provider"`
	} `json:"provider_alias_targets"`
}

func claudeCatalogWindows(env environment) map[string]int {
	dir, err := configPath(env, "CLAUDE_CONFIG_DIR", ".claude", "cache/model-catalog")
	if err != nil {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(dir, "published-*.json"))
	var latest int64
	var windows map[string]int
	for _, file := range files {
		var published struct {
			FetchedAt int64 `json:"fetchedAt"`
			Document  struct {
				Surfaces struct {
					CC struct {
						Configs []claudeCatalogConfig `json:"model_selector_config"`
					} `json:"cc"`
				} `json:"surfaces"`
			} `json:"document"`
		}
		data, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(data, &published) != nil || published.FetchedAt <= latest {
			continue
		}
		for _, config := range published.Document.Surfaces.CC.Configs {
			if config.ID == "cc" {
				if known := config.windows(); len(known) > 0 {
					windows, latest = known, published.FetchedAt
				}
			}
		}
	}
	return windows
}

func (config claudeCatalogConfig) windows() map[string]int {
	windows := make(map[string]int)
	for _, model := range config.Models {
		if model.ID != "" && model.Runtime.MaxInputTokens > 0 {
			windows[model.ID] = model.Runtime.MaxInputTokens
		}
	}
	for alias, targets := range config.Aliases {
		capacity := windows[targets.Default]
		for _, id := range targets.PerProvider {
			if windows[id] != capacity {
				capacity = 0
				break
			}
		}
		if capacity > 0 {
			windows[alias] = capacity
		}
	}
	return windows
}
