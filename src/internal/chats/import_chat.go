package chats

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/envelope"
)

// Import modes.
const (
	ImportModeAuto      = "auto"
	ImportModeNative    = "native"
	ImportModeCanonical = "canonical"
	ImportModePrompt    = "prompt"
)

// ImportOptions configures ImportChat.
type ImportOptions struct {
	Source    string
	TargetDef *clis.Definition
	Cwd       string
	Mode      string
	Now       time.Time
}

// ImportResult is the schema-1 result returned by `gig chat import`.
type ImportResult struct {
	Mode           string  `json:"mode"`
	CLI            string  `json:"cli"`
	ID             *string `json:"id"`
	Chat           *string `json:"chat"`
	Path           string  `json:"path"`
	FromExport     string  `json:"from_export"`
	Origin         Origin  `json:"origin"`
	Cwd            string  `json:"cwd"`
	TranscriptPath string  `json:"transcript_path"`
	SummaryPath    *string `json:"summary_path"`
	Prompt         *string `json:"prompt"`
}

// ImportChat restores or converts a snapshot bundle (by ID, directory path, or
// .tar.gz archive) for target CLI opts.TargetDef.
func ImportChat(opts ImportOptions) (ImportResult, error) {
	if opts.TargetDef == nil {
		return ImportResult{}, fmt.Errorf("target CLI definition is required")
	}
	mode := opts.Mode
	if mode == "" {
		mode = ImportModeAuto
	}
	if !validImportMode(mode) {
		return ImportResult{}, envelope.Usage("invalid --mode %q (want auto, native, canonical, or prompt)", mode)
	}
	cwd, err := resolveImportCwd(opts.Cwd)
	if err != nil {
		return ImportResult{}, err
	}
	bundle, err := loadOrImportSource(opts.Source)
	if err != nil {
		return ImportResult{}, err
	}
	resolvedMode, writer, err := resolveImportMode(mode, opts.TargetDef, bundle)
	if err != nil {
		return ImportResult{}, err
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	if resolvedMode == ImportModePrompt {
		return importPromptFallback(bundle, opts.TargetDef.Name, cwd)
	}

	newID, err := newUUIDv4()
	if err != nil {
		return ImportResult{}, err
	}
	var sessionPath string
	if resolvedMode == ImportModeNative {
		sessionPath, err = writer.WriteNative(bundle, newID, cwd, now)
	} else {
		sessionPath, err = writer.WriteCanonical(bundle, newID, cwd, now)
	}
	if err != nil {
		return ImportResult{}, err
	}

	chatRef := opts.TargetDef.Name + ":" + newID
	_ = RecordLineage(chatRef, bundle.Manifest.ID, now)

	var summaryPath *string
	if bundle.SummaryPath != "" {
		summaryPath = ptr(bundle.SummaryPath)
	}
	return ImportResult{
		Mode:           resolvedMode,
		CLI:            opts.TargetDef.Name,
		ID:             ptr(newID),
		Chat:           ptr(chatRef),
		Path:           sessionPath,
		FromExport:     bundle.Manifest.ID,
		Origin:         bundle.Manifest.Origin,
		Cwd:            cwd,
		TranscriptPath: bundle.TranscriptPath,
		SummaryPath:    summaryPath,
		Prompt:         nil,
	}, nil
}

func validImportMode(mode string) bool {
	switch mode {
	case ImportModeAuto, ImportModeNative, ImportModeCanonical, ImportModePrompt:
		return true
	}
	return false
}

func resolveImportCwd(cwd string) (string, error) {
	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("cannot determine working directory: %w", err)
		}
		cwd = wd
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", fmt.Errorf("cannot resolve --cwd: %w", err)
	}
	return abs, nil
}

func loadOrImportSource(source string) (Bundle, error) {
	if ValidExportID(source) {
		return LoadBundle(source)
	}
	bundle, _, err := ImportExternalBundle(source)
	return bundle, err
}

func resolveImportMode(requested string, def *clis.Definition, b Bundle) (string, sessionWriter, error) {
	var writer sessionWriter
	hasWriter := false
	if def.Chat != nil && def.Chat.Import != nil && def.Chat.Import.Reader != "" {
		writer, hasWriter = importWriters[def.Chat.Import.Reader]
	}
	nativeEligible := hasWriter && def.Name == b.Manifest.Origin.CLI && b.Manifest.HasNative && b.NativeDir != ""

	switch requested {
	case ImportModePrompt:
		return ImportModePrompt, nil, nil
	case ImportModeNative:
		if !hasWriter {
			return "", nil, fmt.Errorf("gig cannot natively import %s chats (use --mode prompt)", def.Name)
		}
		if def.Name != b.Manifest.Origin.CLI {
			return "", nil, fmt.Errorf("native import requires matching CLI (export origin is %s, target is %s)", b.Manifest.Origin.CLI, def.Name)
		}
		if !b.Manifest.HasNative || b.NativeDir == "" {
			return "", nil, fmt.Errorf("export %s has no native files (exported with --no-native)", b.Manifest.ID)
		}
		return ImportModeNative, writer, nil
	case ImportModeCanonical:
		if !hasWriter {
			return "", nil, fmt.Errorf("gig cannot write canonical sessions for %s (use --mode prompt)", def.Name)
		}
		return ImportModeCanonical, writer, nil
	default: // auto
		if nativeEligible {
			return ImportModeNative, writer, nil
		}
		if hasWriter {
			return ImportModeCanonical, writer, nil
		}
		return ImportModePrompt, nil, nil
	}
}

func importPromptFallback(b Bundle, targetCLI, cwd string) (ImportResult, error) {
	mdPath := filepath.Join(b.Dir, TranscriptMDFileName)
	md := RenderMarkdown(b)
	if err := writePrivateAtomic(mdPath, []byte(md)); err != nil {
		return ImportResult{}, fmt.Errorf("writing %s: %w", mdPath, err)
	}
	var summaryPath *string
	var promptText string
	if b.SummaryPath != "" {
		summaryPath = ptr(b.SummaryPath)
		promptText = fmt.Sprintf("Load and continue from the exported chat summary at %s and full transcript at %s.", *summaryPath, mdPath)
	} else {
		promptText = fmt.Sprintf("Load and continue from the exported chat transcript at %s.", mdPath)
	}
	return ImportResult{
		Mode:           ImportModePrompt,
		CLI:            targetCLI,
		ID:             nil,
		Chat:           nil,
		Path:           mdPath,
		FromExport:     b.Manifest.ID,
		Origin:         b.Manifest.Origin,
		Cwd:            cwd,
		TranscriptPath: b.TranscriptPath,
		SummaryPath:    summaryPath,
		Prompt:         ptr(promptText),
	}, nil
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generating session uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
