package chats

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PackArchive writes bundleDir into a deterministic .tar.gz archive rooted at
// <id>/ atomically via a sibling temp file and rename.
func PackArchive(bundleDir, id, outPath string) error {
	if err := CheckExportID(id); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	type entry struct {
		rel  string
		info fs.FileInfo
		path string
	}
	var entries []entry
	err := filepath.WalkDir(bundleDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink in bundle: %s", path)
		}
		rel, err := filepath.Rel(bundleDir, path)
		if err != nil {
			return err
		}
		if rel == "." || strings.HasPrefix(filepath.Base(rel), ".") {
			if d.IsDir() && rel != "." {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entries = append(entries, entry{rel: filepath.ToSlash(rel), info: info, path: path})
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })

	tmp, err := os.CreateTemp(filepath.Dir(outPath), ".gig-export-*.tar.gz")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(bundleFileMode); err != nil {
		return err
	}
	gw := gzip.NewWriter(tmp)
	tw := tar.NewWriter(gw)
	mod := entriesModTime(bundleDir)
	if err := tw.WriteHeader(&tar.Header{
		Name:     id + "/",
		Typeflag: tar.TypeDir,
		Mode:     bundleDirMode,
		ModTime:  mod,
	}); err != nil {
		return err
	}
	for _, e := range entries {
		if err := writeTarEntry(tw, id+"/"+e.rel, e.path, e.info, mod); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gw.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func entriesModTime(bundleDir string) time.Time {
	info, err := os.Stat(filepath.Join(bundleDir, ManifestFileName))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime().UTC()
}

func writeTarEntry(tw *tar.Writer, name, path string, info fs.FileInfo, modTime time.Time) error {
	hdr := &tar.Header{Name: name, ModTime: info.ModTime()}
	if !modTime.IsZero() {
		hdr.ModTime = modTime
	}
	if info.IsDir() {
		hdr.Typeflag = tar.TypeDir
		hdr.Name += "/"
		hdr.Mode = bundleDirMode
		return tw.WriteHeader(hdr)
	}
	data, err := readRegularBounded(path, MaxTranscriptBytes)
	if err != nil {
		return err
	}
	hdr.Typeflag = tar.TypeReg
	hdr.Mode = bundleFileMode
	hdr.Size = int64(len(data))
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = tw.Write(data)
	return err
}

// ImportExternalBundle validates a .tar.gz archive or external bundle
// directory and installs it into <state>/gig/exports/<id>/. If an identical
// digest already exists locally, reused is true; if a different digest exists
// for the same ID, it returns an error without overwriting.
func ImportExternalBundle(srcPath string) (Bundle, bool, error) {
	root, err := ExportsRoot()
	if err != nil {
		return Bundle{}, false, err
	}
	info, err := os.Lstat(srcPath)
	if err != nil {
		return Bundle{}, false, fmt.Errorf("cannot read %s: %w", srcPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// Follow symlink only for regular file or real directory via os.Stat?
		// Keep strict: stat target and validate contents safely.
		info, err = os.Stat(srcPath)
		if err != nil {
			return Bundle{}, false, fmt.Errorf("cannot read %s: %w", srcPath, err)
		}
	}

	stageDir, err := os.MkdirTemp(root, ".stage-import-*")
	if err != nil {
		return Bundle{}, false, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()
	if err := os.Chmod(stageDir, bundleDirMode); err != nil {
		return Bundle{}, false, err
	}

	var id string
	if info.IsDir() {
		id, err = stageFromDir(srcPath, stageDir)
	} else {
		id, err = stageFromArchive(srcPath, stageDir)
	}
	if err != nil {
		return Bundle{}, false, err
	}

	m, turns, summary, err := readAndVerifyBundleDir(stageDir, id)
	if err != nil {
		return Bundle{}, false, err
	}

	lock, err := lockExportDir(root)
	if err != nil {
		return Bundle{}, false, err
	}
	defer unlockExportDir(lock)

	targetDir := filepath.Join(root, m.ID)
	if _, statErr := os.Lstat(targetDir); statErr == nil {
		existing, loadErr := loadBundleAtDir(targetDir, m.ID)
		if loadErr != nil {
			return Bundle{}, false, fmt.Errorf("existing export %s is corrupt: %w", m.ID, loadErr)
		}
		if existing.Manifest.Digest == m.Digest {
			return existing, true, nil
		}
		return Bundle{}, false, fmt.Errorf("export %s already exists with a different digest (%s != %s)", m.ID, existing.Manifest.Digest, m.Digest)
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		return Bundle{}, false, err
	}
	cleanup = false
	return buildBundleStruct(m, targetDir, turns, summary), false, nil
}

func stageFromDir(srcDir, stageDir string) (string, error) {
	if err := verifyOwnedDir(srcDir); err != nil {
		return "", err
	}
	var total int64
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink in bundle: %s", path)
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil || rel == "." {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if !allowedBundleRelPath(slashRel) {
			return fmt.Errorf("unexpected bundle entry %q", slashRel)
		}
		dst := filepath.Join(stageDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, bundleDirMode)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("refusing non-regular file in bundle: %s", slashRel)
		}
		data, err := readRegularBounded(path, MaxTranscriptBytes)
		if err != nil {
			return err
		}
		total += int64(len(data))
		if total > MaxArchiveUncompressedBytes {
			return fmt.Errorf("bundle exceeds %d bytes", MaxArchiveUncompressedBytes)
		}
		if err := os.MkdirAll(filepath.Dir(dst), bundleDirMode); err != nil {
			return err
		}
		return writePrivateFile(dst, data)
	})
	if err != nil {
		return "", err
	}
	return "", nil
}

func stageFromArchive(archivePath, stageDir string) (string, error) {
	f, err := openRegularFile(archivePath)
	if err != nil {
		return "", fmt.Errorf("cannot open archive %s: %w", archivePath, err)
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("invalid gzip archive %s: %w", archivePath, err)
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	var totalRead int64
	var rootID string
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("invalid tar archive %s: %w", archivePath, err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeDir {
			return "", fmt.Errorf("archive contains unsupported entry type %q (%s)", hdr.Typeflag, hdr.Name)
		}
		id, rel, err := validateTarEntryName(hdr.Name)
		if err != nil {
			return "", err
		}
		if rootID == "" {
			rootID = id
		} else if rootID != id {
			return "", fmt.Errorf("archive contains multiple root ids (%q and %q)", rootID, id)
		}
		if rel == "" {
			continue // root directory entry itself
		}
		if !allowedBundleRelPath(rel) {
			return "", fmt.Errorf("archive contains unexpected path %q", hdr.Name)
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(rel))
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(dst, bundleDirMode); err != nil {
				return "", err
			}
			continue
		}
		if hdr.Size < 0 || totalRead+hdr.Size > MaxArchiveUncompressedBytes {
			return "", fmt.Errorf("archive exceeds %d uncompressed bytes", MaxArchiveUncompressedBytes)
		}
		data, err := io.ReadAll(io.LimitReader(tr, MaxArchiveUncompressedBytes-totalRead+1))
		if err != nil {
			return "", err
		}
		totalRead += int64(len(data))
		if totalRead > MaxArchiveUncompressedBytes {
			return "", fmt.Errorf("archive exceeds %d uncompressed bytes", MaxArchiveUncompressedBytes)
		}
		if err := os.MkdirAll(filepath.Dir(dst), bundleDirMode); err != nil {
			return "", err
		}
		if err := writePrivateFile(dst, data); err != nil {
			return "", err
		}
	}
	if rootID == "" {
		return "", fmt.Errorf("archive %s is empty", archivePath)
	}
	return rootID, nil
}

func validateTarEntryName(rawName string) (id string, rel string, err error) {
	if rawName == "" || strings.HasPrefix(rawName, "/") || strings.Contains(rawName, `\`) {
		return "", "", fmt.Errorf("archive entry %q is unsafe", rawName)
	}
	trimmed := strings.TrimSuffix(rawName, "/")
	parts := strings.Split(trimmed, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", "", fmt.Errorf("archive entry %q contains unsafe segment", rawName)
		}
	}
	id = parts[0]
	if !ValidExportID(id) {
		return "", "", fmt.Errorf("archive root %q is not a valid export id", id)
	}
	if len(parts) == 1 {
		return id, "", nil
	}
	return id, strings.Join(parts[1:], "/"), nil
}

func allowedBundleRelPath(rel string) bool {
	switch rel {
	case ManifestFileName, TranscriptFileName, TranscriptMDFileName, SummaryFileName, NativeDirName:
		return true
	}
	return strings.HasPrefix(rel, NativeDirName+"/")
}
