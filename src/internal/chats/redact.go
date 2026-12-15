package chats

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
)

const redactedPlaceholder = "[REDACTED]"

var (
	pemPrivateKeyRE = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	awsKeyRE        = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	githubTokenRE   = regexp.MustCompile(`\b(?:ghp|gho|ghs|ghu|ghr)_[A-Za-z0-9_]{16,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}\b`)
	skKeyRE         = regexp.MustCompile(`\bsk-(?:ant-|proj-|svcacct-)?[A-Za-z0-9_-]{16,}\b`)
	googleKeyRE     = regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}\b`)
	bearerTokenRE   = regexp.MustCompile(`(?i)\b(Bearer)\s+[A-Za-z0-9._~+/=-]{12,}`)
	assignSecretRE  = regexp.MustCompile(`(?i)\b(password|passwd|secret|api_key|apikey|access_token|auth_token|token)\s*=\s*(?:"[^"\n\\]*"|'[^'\n\\]*'|[^\s,;'"}\]]+)`)
	colonSecretRE   = regexp.MustCompile(`(?i)\b(password|passwd|secret|api_key|apikey|access_token|auth_token|token):\s+([^\s,;'"}\]]+)`)
)

// RedactString scrubs common credential patterns from s using [REDACTED].
func RedactString(s string) string {
	s = pemPrivateKeyRE.ReplaceAllString(s, redactedPlaceholder)
	s = awsKeyRE.ReplaceAllString(s, redactedPlaceholder)
	s = githubTokenRE.ReplaceAllString(s, redactedPlaceholder)
	s = skKeyRE.ReplaceAllString(s, redactedPlaceholder)
	s = googleKeyRE.ReplaceAllString(s, redactedPlaceholder)
	s = bearerTokenRE.ReplaceAllString(s, "${1} "+redactedPlaceholder)
	s = assignSecretRE.ReplaceAllString(s, "${1}="+redactedPlaceholder)
	s = colonSecretRE.ReplaceAllString(s, "${1}: "+redactedPlaceholder)
	return s
}

// RedactTurns returns a copy of turns with all string fields redacted.
func RedactTurns(turns []Turn) []Turn {
	out := make([]Turn, len(turns))
	for i, t := range turns {
		parts := make([]Part, len(t.Parts))
		for j, p := range t.Parts {
			p.Text = RedactString(p.Text)
			if p.Input != nil {
				p.Input = redactAny(p.Input)
			}
			if p.Output != nil {
				p.Output = redactAny(p.Output)
			}
			parts[j] = p
		}
		t.Parts = parts
		out[i] = t
	}
	return out
}

func redactAny(v any) any {
	switch val := v.(type) {
	case string:
		return RedactString(val)
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = redactAny(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			if isSecretKey(k) {
				if _, isStr := item.(string); isStr {
					out[k] = redactedPlaceholder
					continue
				}
			}
			out[k] = redactAny(item)
		}
		return out
	default:
		return v
	}
}

func isSecretKey(k string) bool {
	switch strings.ToLower(k) {
	case "password", "passwd", "secret", "api_key", "apikey", "access_token", "auth_token", "token":
		return true
	}
	return false
}

func redactNativeFiles(files []NativeFile) []NativeFile {
	if len(files) == 0 {
		return nil
	}
	out := make([]NativeFile, len(files))
	for i, f := range files {
		out[i] = NativeFile{
			RelPath: f.RelPath,
			Data:    redactNativeBytes(filepath.Ext(f.RelPath), f.Data),
		}
	}
	return out
}

func redactNativeBytes(ext string, data []byte) []byte {
	switch strings.ToLower(ext) {
	case ".jsonl":
		var buf bytes.Buffer
		forEachLine(data, func(line []byte) {
			var v any
			if json.Unmarshal(line, &v) == nil {
				if encoded, err := json.Marshal(redactAny(v)); err == nil {
					buf.Write(encoded)
					buf.WriteByte('\n')
					return
				}
			}
			buf.WriteString(RedactString(string(line)))
			buf.WriteByte('\n')
		})
		return buf.Bytes()
	case ".json":
		var v any
		if json.Unmarshal(data, &v) == nil {
			if encoded, err := json.MarshalIndent(redactAny(v), "", "  "); err == nil {
				return append(encoded, '\n')
			}
		}
	}
	return []byte(RedactString(string(data)))
}
