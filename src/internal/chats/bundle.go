package chats

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/envelope"
)

const (
	// ExportSchema is the schema version for manifest.yaml and export/import JSON.
	ExportSchema = 1

	// ExportsDirName is the subdirectory under <state>/gig/ for snapshot bundles.
	ExportsDirName = "exports"

	// Bundle filenames.
	ManifestFileName     = "manifest.yaml"
	TranscriptFileName   = "transcript.jsonl"
	TranscriptMDFileName = "transcript.md"
	SummaryFileName      = "summary.md"
	NativeDirName        = "native"
	LineageFileName      = ".lineage.jsonl"

	// Resource bounds.
	MaxSummaryBytes             = 1 << 20   // 1 MiB
	MaxTranscriptBytes          = 64 << 20  // 64 MiB
	MaxArchiveUncompressedBytes = 128 << 20 // 128 MiB
	MaxIDAttempts               = 64

	bundleDirMode  = 0o700
	bundleFileMode = 0o600
	base36Alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	exportIDDate   = "060102"
	exportIDRand   = 6
)

// Canonical turn roles.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleSystem    = "system"
)

// Canonical part types.
const (
	PartTypeText       = "text"
	PartTypeThinking   = "thinking"
	PartTypeToolUse    = "tool_use"
	PartTypeToolResult = "tool_result"
)

var exportIDRe = regexp.MustCompile(`^[0-9]{6}-[0-9a-z]{6}$`)

// Part is one canonical element inside a conversation turn.
type Part struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Input     any    `json:"input,omitempty"`
	ToolUseID string `json:"tool_use_id,omitempty"`
	Output    any    `json:"output,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
}

// Turn is one canonical provider-neutral conversation turn in transcript.jsonl.
type Turn struct {
	Seq   int    `json:"seq"`
	Ts    string `json:"ts,omitempty"`
	Role  string `json:"role"`
	Model string `json:"model,omitempty"`
	Parts []Part `json:"parts"`
}

// Origin describes the source CLI session that produced a snapshot.
type Origin struct {
	CLI   string `yaml:"cli" json:"cli"`
	ID    string `yaml:"id" json:"id"`
	Cwd   string `yaml:"cwd,omitempty" json:"cwd,omitempty"`
	Host  string `yaml:"host,omitempty" json:"host,omitempty"`
	Model string `yaml:"model,omitempty" json:"model,omitempty"`
}

// Manifest is the schema-1 metadata stored in manifest.yaml inside a bundle.
type Manifest struct {
	Schema      int      `yaml:"schema" json:"schema"`
	ID          string   `yaml:"id" json:"id"`
	ExportedAt  string   `yaml:"exported_at" json:"exported_at"`
	Origin      Origin   `yaml:"origin" json:"origin"`
	Parent      string   `yaml:"parent,omitempty" json:"parent,omitempty"`
	TurnCount   int      `yaml:"turn_count" json:"turn_count"`
	Digest      string   `yaml:"digest" json:"digest"`
	Redacted    bool     `yaml:"redacted" json:"redacted"`
	HasNative   bool     `yaml:"has_native" json:"has_native"`
	HasSummary  bool     `yaml:"has_summary" json:"has_summary"`
	NativeFiles []string `yaml:"native_files,omitempty" json:"native_files,omitempty"`
}

// NativeFile is one raw native session file copied into native/.
type NativeFile struct {
	RelPath string
	Data    []byte
}

// Bundle is a loaded snapshot bundle on disk.
type Bundle struct {
	Manifest       Manifest
	Dir            string
	TranscriptPath string
	SummaryPath    string
	NativeDir      string
	Turns          []Turn
	Summary        string
}

// ExportListRow is one row returned by `gig chat export ls`.
type ExportListRow struct {
	ID         string  `json:"id"`
	Origin     Origin  `json:"origin"`
	Parent     *string `json:"parent"`
	TurnCount  int     `json:"turn_count"`
	HasNative  bool    `json:"has_native"`
	HasSummary bool    `json:"has_summary"`
	Redacted   bool    `json:"redacted"`
	ExportedAt string  `json:"exported_at"`
	Path       string  `json:"path"`
}

// ExportShowResult is returned by `gig chat export show`.
type ExportShowResult struct {
	Schema      int      `json:"schema"`
	ID          string   `json:"id"`
	Path        string   `json:"path"`
	Transcript  string   `json:"transcript_path"`
	SummaryPath *string  `json:"summary_path"`
	NativeDir   *string  `json:"native_dir"`
	NativeFiles []string `json:"native_files,omitempty"`
	Origin      Origin   `json:"origin"`
	Parent      *string  `json:"parent"`
	TurnCount   int      `json:"turn_count"`
	Digest      string   `json:"digest"`
	Redacted    bool     `json:"redacted"`
	HasNative   bool     `json:"has_native"`
	HasSummary  bool     `json:"has_summary"`
	ExportedAt  string   `json:"exported_at"`
}

// ExportRemoveResult is returned by `gig chat export rm`.
type ExportRemoveResult struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Removed bool   `json:"removed"`
}

// SaveOptions configures SaveBundle.
type SaveOptions struct {
	Origin   Origin
	Parent   string
	Turns    []Turn
	Native   []NativeFile
	NoNative bool
	Summary  []byte
	Redact   bool
	Now      time.Time
}

// ValidExportID reports whether id matches YYMMDD-xxxxxx.
func ValidExportID(id string) bool {
	return exportIDRe.MatchString(id)
}

// CheckExportID validates id and returns a usage error on mismatch.
func CheckExportID(id string) error {
	if !ValidExportID(id) {
		return envelope.Usage("invalid export id %q (want YYMMDD-xxxxxx)", id)
	}
	return nil
}

// GenerateExportID creates a UTC YYMMDD-xxxxxx identifier using crypto/rand.
func GenerateExportID(now time.Time) (string, error) {
	if now.IsZero() {
		now = time.Now()
	}
	var out [exportIDRand]byte
	var buf [16]byte
	i := 0
	for i < exportIDRand {
		if _, err := rand.Read(buf[:]); err != nil {
			return "", fmt.Errorf("generating export id: %w", err)
		}
		for _, b := range buf {
			if b >= 252 { // 252 = 7 * 36: rejection sampling eliminates modulo bias
				continue
			}
			out[i] = base36Alphabet[b%36]
			i++
			if i == exportIDRand {
				break
			}
		}
	}
	return now.UTC().Format(exportIDDate) + "-" + string(out[:]), nil
}

// ExportsRoot ensures <state>/gig/exports exists with hardened permissions
// (0700, owned by current uid, no symlinks).
func ExportsRoot() (string, error) {
	return ensureStateSubdir(ExportsDirName)
}

// exportsDirPath computes <state>/gig/exports without touching the filesystem.
func exportsDirPath() (string, error) {
	state, err := config.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(state, ExportsDirName), nil
}

// existingExportsRoot returns <state>/gig/exports if it already exists and is
// an owned real directory, without creating any directories on disk.
func existingExportsRoot() (string, bool, error) {
	dir, err := exportsDirPath()
	if err != nil {
		return "", false, err
	}
	if err := verifyOwnedDir(dir); err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	return dir, true, nil
}

// ValidateSummary verifies a summary payload is valid non-empty UTF-8 within
// MaxSummaryBytes.
func ValidateSummary(data []byte) ([]byte, error) {
	if len(data) > MaxSummaryBytes {
		return nil, envelope.Usage("summary exceeds %d bytes", MaxSummaryBytes)
	}
	if !utf8.Valid(data) {
		return nil, envelope.Usage("summary must be valid UTF-8")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, envelope.Usage("summary must not be empty")
	}
	return data, nil
}

// ReadSummarySource reads a summary from a file path or "-" (stdin) and validates it.
func ReadSummarySource(src string, stdin io.Reader) ([]byte, error) {
	if src == "" {
		return nil, envelope.Usage("--summary requires a file path or -")
	}
	var r io.Reader
	if src == "-" {
		r = stdin
	} else {
		f, err := openRegularFile(src)
		if err != nil {
			return nil, fmt.Errorf("cannot read summary %s: %w", src, err)
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxSummaryBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading summary: %w", err)
	}
	return ValidateSummary(data)
}

// EncodeTranscript serializes turns into canonical JSONL with 1-based seq.
func EncodeTranscript(turns []Turn) ([]byte, error) {
	var buf bytes.Buffer
	for i := range turns {
		t := turns[i]
		if !validCanonicalRole(t.Role) {
			return nil, fmt.Errorf("turn %d has invalid role %q", i+1, t.Role)
		}
		t.Seq = i + 1
		line, err := json.Marshal(t)
		if err != nil {
			return nil, err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// DecodeTranscript parses canonical transcript.jsonl bytes.
func DecodeTranscript(data []byte) ([]Turn, error) {
	if len(data) > MaxTranscriptBytes {
		return nil, fmt.Errorf("transcript exceeds %d bytes", MaxTranscriptBytes)
	}
	var turns []Turn
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), MaxTranscriptBytes)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var t Turn
		if err := json.Unmarshal(line, &t); err != nil {
			return nil, fmt.Errorf("invalid transcript line: %w", err)
		}
		if !validCanonicalRole(t.Role) {
			return nil, fmt.Errorf("invalid transcript role %q", t.Role)
		}
		turns = append(turns, t)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return turns, nil
}

func validCanonicalRole(role string) bool {
	return role == RoleUser || role == RoleAssistant || role == RoleSystem
}

// sha256Digest returns "sha256:<hex>".
func sha256Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// SaveBundle persists a new immutable snapshot under <state>/gig/exports/<id>/.
func SaveBundle(opts SaveOptions) (Bundle, error) {
	root, err := ExportsRoot()
	if err != nil {
		return Bundle{}, err
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	turns := cloneTurns(opts.Turns)
	var summaryBytes []byte
	if opts.Summary != nil {
		summaryBytes, err = ValidateSummary(opts.Summary)
		if err != nil {
			return Bundle{}, err
		}
	}
	var nativeFiles []NativeFile
	if !opts.NoNative {
		nativeFiles = opts.Native
	}
	if opts.Redact {
		turns = RedactTurns(turns)
		if summaryBytes != nil {
			summaryBytes = []byte(RedactString(string(summaryBytes)))
		}
		nativeFiles = redactNativeFiles(nativeFiles)
	}
	transcriptBytes, err := EncodeTranscript(turns)
	if err != nil {
		return Bundle{}, err
	}
	return commitNewBundle(root, opts, now, turns, transcriptBytes, summaryBytes, nativeFiles)
}

func commitNewBundle(root string, opts SaveOptions, now time.Time, turns []Turn, transcriptBytes, summaryBytes []byte, nativeFiles []NativeFile) (Bundle, error) {
	stageDir, err := os.MkdirTemp(root, ".stage-*")
	if err != nil {
		return Bundle{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()
	if err := os.Chmod(stageDir, bundleDirMode); err != nil {
		return Bundle{}, err
	}
	nativeRelPaths, err := writeBundlePayloads(stageDir, transcriptBytes, summaryBytes, nativeFiles)
	if err != nil {
		return Bundle{}, err
	}

	lock, err := lockExportDir(root)
	if err != nil {
		return Bundle{}, err
	}
	defer unlockExportDir(lock)

	id, targetDir, err := allocateUniqueBundleDir(root, now)
	if err != nil {
		return Bundle{}, err
	}
	manifest := Manifest{
		Schema:      ExportSchema,
		ID:          id,
		ExportedAt:  now.Format(time.RFC3339),
		Origin:      opts.Origin,
		Parent:      opts.Parent,
		TurnCount:   len(turns),
		Digest:      sha256Digest(transcriptBytes),
		Redacted:    opts.Redact,
		HasNative:   len(nativeRelPaths) > 0,
		HasSummary:  summaryBytes != nil,
		NativeFiles: nativeRelPaths,
	}
	manifestBytes, err := yaml.Marshal(manifest)
	if err != nil {
		return Bundle{}, err
	}
	if err := writePrivateFile(filepath.Join(stageDir, ManifestFileName), manifestBytes); err != nil {
		return Bundle{}, err
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		return Bundle{}, err
	}
	cleanup = false
	return buildBundleStruct(manifest, targetDir, turns, string(summaryBytes)), nil
}

func allocateUniqueBundleDir(root string, now time.Time) (string, string, error) {
	for range MaxIDAttempts {
		id, err := GenerateExportID(now)
		if err != nil {
			return "", "", err
		}
		target := filepath.Join(root, id)
		if _, err := os.Lstat(target); os.IsNotExist(err) {
			return id, target, nil
		}
	}
	return "", "", errors.New("exhausted snapshot id attempts")
}

func writeBundlePayloads(stageDir string, transcriptBytes, summaryBytes []byte, nativeFiles []NativeFile) ([]string, error) {
	if err := writePrivateFile(filepath.Join(stageDir, TranscriptFileName), transcriptBytes); err != nil {
		return nil, err
	}
	if summaryBytes != nil {
		if err := writePrivateFile(filepath.Join(stageDir, SummaryFileName), summaryBytes); err != nil {
			return nil, err
		}
	}
	if len(nativeFiles) == 0 {
		return nil, nil
	}
	nativeRoot := filepath.Join(stageDir, NativeDirName)
	if err := os.MkdirAll(nativeRoot, bundleDirMode); err != nil {
		return nil, err
	}
	rels := make([]string, 0, len(nativeFiles))
	for _, nf := range nativeFiles {
		clean := filepath.Clean(filepath.FromSlash(nf.RelPath))
		if filepath.IsAbs(clean) || clean == "." || strings.HasPrefix(clean, "..") {
			return nil, fmt.Errorf("invalid native relative path %q", nf.RelPath)
		}
		dst := filepath.Join(nativeRoot, clean)
		if err := os.MkdirAll(filepath.Dir(dst), bundleDirMode); err != nil {
			return nil, err
		}
		if err := writePrivateFile(dst, nf.Data); err != nil {
			return nil, err
		}
		rels = append(rels, filepath.ToSlash(clean))
	}
	sort.Strings(rels)
	return rels, nil
}

func writePrivateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, bundleFileMode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(bundleFileMode); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// LoadBundle reads and validates an existing snapshot bundle by ID.
func LoadBundle(id string) (Bundle, error) {
	if err := CheckExportID(id); err != nil {
		return Bundle{}, err
	}
	root, ok, err := existingExportsRoot()
	if err != nil {
		return Bundle{}, err
	}
	if !ok {
		return Bundle{}, fmt.Errorf("export %s not found", id)
	}
	dir := filepath.Join(root, id)
	return loadBundleAtDir(dir, id)
}

func loadBundleAtDir(dir, expectedID string) (Bundle, error) {
	if err := verifyOwnedDir(dir); err != nil {
		return Bundle{}, fmt.Errorf("export %s not found: %w", expectedID, err)
	}
	m, turns, summary, err := readAndVerifyBundleDir(dir, expectedID)
	if err != nil {
		return Bundle{}, err
	}
	return buildBundleStruct(m, dir, turns, summary), nil
}

func readAndVerifyBundleDir(dir, expectedID string) (Manifest, []Turn, string, error) {
	mBytes, err := readRegularBounded(filepath.Join(dir, ManifestFileName), MaxSummaryBytes)
	if err != nil {
		return Manifest{}, nil, "", fmt.Errorf("export %s manifest: %w", expectedID, err)
	}
	var m Manifest
	if err := yaml.Unmarshal(mBytes, &m); err != nil {
		return Manifest{}, nil, "", fmt.Errorf("export %s manifest: %w", expectedID, err)
	}
	if m.Schema != ExportSchema {
		return Manifest{}, nil, "", fmt.Errorf("export %s unsupported schema %d", expectedID, m.Schema)
	}
	if expectedID != "" && m.ID != expectedID {
		return Manifest{}, nil, "", fmt.Errorf("export %s manifest id mismatch (%q)", expectedID, m.ID)
	}
	if err := CheckExportID(m.ID); err != nil {
		return Manifest{}, nil, "", fmt.Errorf("export %q has invalid manifest id", m.ID)
	}
	tBytes, err := readRegularBounded(filepath.Join(dir, TranscriptFileName), MaxTranscriptBytes)
	if err != nil {
		return Manifest{}, nil, "", fmt.Errorf("export %s transcript: %w", m.ID, err)
	}
	if got := sha256Digest(tBytes); got != m.Digest {
		return Manifest{}, nil, "", fmt.Errorf("export %s digest mismatch (want %s, got %s)", m.ID, m.Digest, got)
	}
	turns, err := DecodeTranscript(tBytes)
	if err != nil {
		return Manifest{}, nil, "", fmt.Errorf("export %s transcript: %w", m.ID, err)
	}
	var summary string
	if m.HasSummary {
		sBytes, err := readRegularBounded(filepath.Join(dir, SummaryFileName), MaxSummaryBytes)
		if err != nil {
			return Manifest{}, nil, "", fmt.Errorf("export %s summary: %w", m.ID, err)
		}
		if _, err := ValidateSummary(sBytes); err != nil {
			return Manifest{}, nil, "", fmt.Errorf("export %s summary: %w", m.ID, err)
		}
		summary = string(sBytes)
	}
	if m.HasNative {
		for _, rel := range m.NativeFiles {
			clean := filepath.Clean(filepath.FromSlash(rel))
			if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
				return Manifest{}, nil, "", fmt.Errorf("export %s invalid native path %q", m.ID, rel)
			}
			p := filepath.Join(dir, NativeDirName, clean)
			if !regularFile(p) {
				return Manifest{}, nil, "", fmt.Errorf("export %s missing native file %s", m.ID, rel)
			}
		}
	}
	return m, turns, summary, nil
}

func verifyOwnedDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is not a real directory", dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s is owned by uid %d", dir, st.Uid)
	}
	return nil
}

func readRegularBounded(path string, limit int64) ([]byte, error) {
	f, err := openRegularFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", filepath.Base(path), limit)
	}
	return data, nil
}

func buildBundleStruct(m Manifest, dir string, turns []Turn, summary string) Bundle {
	b := Bundle{
		Manifest:       m,
		Dir:            dir,
		TranscriptPath: filepath.Join(dir, TranscriptFileName),
		Turns:          turns,
		Summary:        summary,
	}
	if m.HasSummary {
		b.SummaryPath = filepath.Join(dir, SummaryFileName)
	}
	if m.HasNative {
		b.NativeDir = filepath.Join(dir, NativeDirName)
	}
	return b
}

// ShowBundle returns the metadata and file paths of an export without
// returning conversation text.
func ShowBundle(id string) (ExportShowResult, error) {
	b, err := LoadBundle(id)
	if err != nil {
		return ExportShowResult{}, err
	}
	var parent, summaryPath, nativeDir *string
	if b.Manifest.Parent != "" {
		parent = ptr(b.Manifest.Parent)
	}
	if b.SummaryPath != "" {
		summaryPath = ptr(b.SummaryPath)
	}
	if b.NativeDir != "" {
		nativeDir = ptr(b.NativeDir)
	}
	return ExportShowResult{
		Schema:      b.Manifest.Schema,
		ID:          b.Manifest.ID,
		Path:        b.Dir,
		Transcript:  b.TranscriptPath,
		SummaryPath: summaryPath,
		NativeDir:   nativeDir,
		NativeFiles: b.Manifest.NativeFiles,
		Origin:      b.Manifest.Origin,
		Parent:      parent,
		TurnCount:   b.Manifest.TurnCount,
		Digest:      b.Manifest.Digest,
		Redacted:    b.Manifest.Redacted,
		HasNative:   b.Manifest.HasNative,
		HasSummary:  b.Manifest.HasSummary,
		ExportedAt:  b.Manifest.ExportedAt,
	}, nil
}

// ListBundles lists snapshots under <state>/gig/exports/ newest-first.
func ListBundles(limit int) ([]ExportListRow, error) {
	root, ok, err := existingExportsRoot()
	if err != nil {
		return nil, err
	}
	if !ok {
		return []ExportListRow{}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	rows := make([]ExportListRow, 0)
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || !ValidExportID(name) {
			continue
		}
		dir := filepath.Join(root, name)
		mBytes, err := readRegularBounded(filepath.Join(dir, ManifestFileName), MaxSummaryBytes)
		if err != nil {
			continue
		}
		var m Manifest
		if yaml.Unmarshal(mBytes, &m) != nil || m.Schema != ExportSchema || m.ID != name {
			continue
		}
		var parent *string
		if m.Parent != "" {
			parent = ptr(m.Parent)
		}
		rows = append(rows, ExportListRow{
			ID:         m.ID,
			Origin:     m.Origin,
			Parent:     parent,
			TurnCount:  m.TurnCount,
			HasNative:  m.HasNative,
			HasSummary: m.HasSummary,
			Redacted:   m.Redacted,
			ExportedAt: m.ExportedAt,
			Path:       dir,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ExportedAt != rows[j].ExportedAt {
			return rows[i].ExportedAt > rows[j].ExportedAt
		}
		return rows[i].ID > rows[j].ID
	})
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

// RemoveBundle validates id and deletes <state>/gig/exports/<id>/.
func RemoveBundle(id string) (ExportRemoveResult, error) {
	if err := CheckExportID(id); err != nil {
		return ExportRemoveResult{}, err
	}
	root, ok, err := existingExportsRoot()
	if err != nil {
		return ExportRemoveResult{}, err
	}
	if !ok {
		return ExportRemoveResult{}, fmt.Errorf("export %s not found", id)
	}
	dir := filepath.Join(root, id)
	if err := verifyOwnedDir(dir); err != nil {
		if os.IsNotExist(err) {
			return ExportRemoveResult{}, fmt.Errorf("export %s not found", id)
		}
		return ExportRemoveResult{}, err
	}
	lock, err := lockExportDir(root)
	if err != nil {
		return ExportRemoveResult{}, err
	}
	defer unlockExportDir(lock)
	if err := os.RemoveAll(dir); err != nil {
		return ExportRemoveResult{}, err
	}
	return ExportRemoveResult{ID: id, Path: dir, Removed: true}, nil
}

func cloneTurns(turns []Turn) []Turn {
	out := make([]Turn, len(turns))
	for i, t := range turns {
		t.Parts = append([]Part(nil), t.Parts...)
		out[i] = t
	}
	return out
}
