package chats

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

// ExportOptions configures ExportChat.
type ExportOptions struct {
	Def      *clis.Definition
	ID       string
	Summary  []byte
	NoNative bool
	Redact   bool
	OutPath  string
	Now      time.Time
}

// ExportResult is the schema-1 result returned by `gig chat export`.
type ExportResult struct {
	ID         string  `json:"id"`
	Path       string  `json:"path"`
	Archive    *string `json:"archive,omitempty"`
	Origin     Origin  `json:"origin"`
	Parent     *string `json:"parent"`
	TurnCount  int     `json:"turn_count"`
	Digest     string  `json:"digest"`
	Redacted   bool    `json:"redacted"`
	HasNative  bool    `json:"has_native"`
	HasSummary bool    `json:"has_summary"`
	ExportedAt string  `json:"exported_at"`
}

type parsedChat struct {
	Cwd    string
	Model  string
	Turns  []Turn
	Native []NativeFile
}

type exportParser func(id, path string, data []byte) (parsedChat, error)

var exportParsers = map[string]exportParser{
	clis.ChatReaderClaude:   parseClaudeExport,
	clis.ChatReaderCodex:    parseCodexExport,
	clis.ChatReaderPi:       parsePiExport,
	clis.ChatReaderCopilot:  parseCopilotExport,
	clis.ChatReaderOpencode: parseOpencodeExport,
	clis.ChatReaderKimi:     parseKimiExport,
	clis.ChatReaderAgy:      parseAgyExport,
}

// ExportChat locates a native CLI chat, parses it into a canonical snapshot
// bundle under <state>/gig/exports/<id>/, and optionally writes a .tar.gz
// archive to opts.OutPath.
func ExportChat(opts ExportOptions) (ExportResult, error) {
	if opts.Def == nil {
		return ExportResult{}, fmt.Errorf("CLI definition is required")
	}
	if opts.Def.Chat == nil || opts.Def.Chat.Export == nil || opts.Def.Chat.Export.Reader == "" {
		return ExportResult{}, fmt.Errorf("gig cannot export %s chats", opts.Def.Name)
	}
	parser, ok := exportParsers[opts.Def.Chat.Export.Reader]
	if !ok {
		return ExportResult{}, fmt.Errorf("gig cannot export %s chats (unknown reader %q)", opts.Def.Name, opts.Def.Chat.Export.Reader)
	}
	located, err := Locate(opts.Def, opts.ID)
	if err != nil {
		return ExportResult{}, err
	}
	data, err := readRegularBounded(located.Path, MaxTranscriptBytes)
	if err != nil {
		return ExportResult{}, fmt.Errorf("cannot read %s chat %s: %w", opts.Def.Name, opts.ID, err)
	}
	parsed, err := parser(opts.ID, located.Path, data)
	if err != nil {
		return ExportResult{}, fmt.Errorf("cannot parse %s chat %s: %w", opts.Def.Name, opts.ID, err)
	}
	host, _ := os.Hostname()
	origin := Origin{
		CLI:   opts.Def.Name,
		ID:    opts.ID,
		Cwd:   parsed.Cwd,
		Host:  host,
		Model: parsed.Model,
	}
	parent := LookupParentExport(opts.Def.Name + ":" + opts.ID)
	bundle, err := SaveBundle(SaveOptions{
		Origin:   origin,
		Parent:   parent,
		Turns:    parsed.Turns,
		Native:   parsed.Native,
		NoNative: opts.NoNative,
		Summary:  opts.Summary,
		Redact:   opts.Redact,
		Now:      opts.Now,
	})
	if err != nil {
		return ExportResult{}, err
	}
	var archivePtr *string
	if opts.OutPath != "" {
		absOut, err := filepath.Abs(opts.OutPath)
		if err != nil {
			absOut = opts.OutPath
		}
		if err := PackArchive(bundle.Dir, bundle.Manifest.ID, absOut); err != nil {
			return ExportResult{}, err
		}
		archivePtr = ptr(absOut)
	}
	var parentPtr *string
	if bundle.Manifest.Parent != "" {
		parentPtr = ptr(bundle.Manifest.Parent)
	}
	return ExportResult{
		ID:         bundle.Manifest.ID,
		Path:       bundle.Dir,
		Archive:    archivePtr,
		Origin:     bundle.Manifest.Origin,
		Parent:     parentPtr,
		TurnCount:  bundle.Manifest.TurnCount,
		Digest:     bundle.Manifest.Digest,
		Redacted:   bundle.Manifest.Redacted,
		HasNative:  bundle.Manifest.HasNative,
		HasSummary: bundle.Manifest.HasSummary,
		ExportedAt: bundle.Manifest.ExportedAt,
	}, nil
}
