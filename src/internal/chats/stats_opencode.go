package chats

import (
	"encoding/json"
	"strings"
	"time"
)

// opencodeAutoModel is the id opencode records when it chose the model itself.
const opencodeAutoModel = "auto"

type opencodeBody struct {
	Type    string `json:"type"`
	Role    string `json:"role"`
	Variant string `json:"variant"`
	Model   struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
		Variant    string `json:"variant"`
	} `json:"model"`
	Tokens *struct {
		Input     int `json:"input"`
		Output    int `json:"output"`
		Reasoning int `json:"reasoning"`
		Cache     struct {
			Read  int `json:"read"`
			Write int `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
	Time struct {
		Created    float64 `json:"created"`
		FirstToken float64 `json:"firstToken"`
		Completed  float64 `json:"completed"`
		Updated    float64 `json:"updated"`
	} `json:"time"`
}

type opencodeMessage struct {
	opencodeBody
	Info *opencodeBody `json:"info"` // the body may be wrapped
}

func (m opencodeMessage) body() opencodeBody {
	if m.Info != nil {
		return *m.Info
	}
	return m.opencodeBody
}

type opencodeDocument struct {
	Info     opencodeBody      `json:"info"`
	Messages []opencodeMessage `json:"messages"`
}

// parseOpencodeStats reads a sanitized session export: the latest assistant
// message with tokens. Reasoning tokens count apart from output in opencode,
// and the message's own timestamps give tps.
func parseOpencodeStats(data []byte) (measurement, bool) {
	var doc opencodeDocument
	if json.Unmarshal(data, &doc) != nil {
		return measurement{}, false
	}
	for i := len(doc.Messages) - 1; i >= 0; i-- {
		b := doc.Messages[i].body()
		if (b.Type != "assistant" && b.Role != "assistant") || b.Tokens == nil {
			continue
		}
		t := b.Tokens
		out := t.Output + t.Reasoning
		used := t.Input + t.Cache.Read + t.Cache.Write + out
		if used <= 0 {
			continue
		}
		model, effort := opencodeModelAndEffort(b, doc.Info)
		return measurement{
			Model:      model,
			Effort:     effort,
			Used:       used,
			Output:     intPtr(out),
			TPS:        tokensPerSecond(out, opencodeGenerationSeconds(b)),
			ObservedAt: opencodeObserved(b, doc.Info),
		}, true
	}
	return measurement{}, false
}

// opencodeModelAndEffort resolves providerID/id for a message that names its
// model (else the session's own model; "auto" names none) and splits any
// trailing #<variant> into Effort, falling back to the message/session variant
// field.
func opencodeModelAndEffort(b, info opencodeBody) (string, string) {
	model := opencodeModel(b, info)
	if base, variant, ok := strings.Cut(model, "#"); ok && base != "" {
		return base, variant
	}
	for _, v := range []string{b.Variant, b.Model.Variant, info.Variant, info.Model.Variant} {
		if v != "" {
			return model, v
		}
	}
	return model, ""
}

// opencodeModel is providerID/id for a message that names its model, else the
// session's own model; "auto" names none.
func opencodeModel(b, info opencodeBody) string {
	id := b.Model.ID
	if id == "" || id == opencodeAutoModel {
		return info.Model.ID
	}
	if b.Model.ProviderID != "" && !strings.Contains(id, "/") {
		return b.Model.ProviderID + "/" + id
	}
	return id
}

func opencodeObserved(b, info opencodeBody) (t time.Time) {
	for _, ms := range []float64{b.Time.Completed, b.Time.Created, info.Time.Updated} {
		if ms > 0 {
			return epochMillis(ms)
		}
	}
	return t
}

// opencodeGenerationSeconds is the streaming time: first token to completion,
// else creation to completion; zero when the message has no completion.
func opencodeGenerationSeconds(b opencodeBody) float64 {
	done := b.Time.Completed
	switch {
	case done <= 0:
		return 0
	case b.Time.FirstToken > 0 && done > b.Time.FirstToken:
		return (done - b.Time.FirstToken) / 1000
	case b.Time.Created > 0 && done > b.Time.Created:
		return (done - b.Time.Created) / 1000
	}
	return 0
}
