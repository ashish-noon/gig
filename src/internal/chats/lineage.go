package chats

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const maxLineageBytes = 8 << 20 // 8 MiB fail-open scan cap

type lineageRecord struct {
	Chat       string `json:"chat"`
	ExportID   string `json:"export_id"`
	ImportedAt string `json:"imported_at"`
}

// RecordLineage appends a <cli>:<new-id> -> <export_id> edge to
// <state>/gig/exports/.lineage.jsonl under flock.
func RecordLineage(chatRef, exportID string, now time.Time) error {
	if chatRef == "" || !ValidExportID(exportID) {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	root, err := ExportsRoot()
	if err != nil {
		return err
	}
	lock, err := lockExportDir(root)
	if err != nil {
		return err
	}
	defer unlockExportDir(lock)

	line, err := json.Marshal(lineageRecord{
		Chat:       chatRef,
		ExportID:   exportID,
		ImportedAt: now.Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	line = append(line, '\n')

	path := filepath.Join(root, LineageFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, bundleFileMode)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(line); err != nil {
		return err
	}
	return f.Chmod(bundleFileMode)
}

// LookupParentExport returns the newest valid export_id associated with
// chatRef in .lineage.jsonl. Missing, symlinked, or corrupt records fail open
// and return "".
func LookupParentExport(chatRef string) string {
	if chatRef == "" {
		return ""
	}
	root, ok, err := existingExportsRoot()
	if err != nil || !ok {
		return ""
	}
	data, err := readRegularBounded(filepath.Join(root, LineageFileName), maxLineageBytes)
	if err != nil {
		return ""
	}
	var newest string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 16*1024), maxLineageBytes)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec lineageRecord
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		if rec.Chat == chatRef && ValidExportID(rec.ExportID) {
			newest = rec.ExportID
		}
	}
	return newest
}
