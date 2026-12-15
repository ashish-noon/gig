package chats

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/config"
	"github.com/sahil87/gig/internal/proc"
)

const (
	// exportTimeout bounds the CLI's export subprocess, its children included.
	exportTimeout = 15 * time.Second
	// exportMaxBytes bounds the captured stdout.
	exportMaxBytes = 32 << 20
	// exportGrace is how long a handed-out export path stays valid.
	exportGrace = time.Hour
	// exportCap bounds the in-grace artifacts; at the cap a new export is
	// refused rather than evicting a path already handed out.
	exportCap = 16
)

var (
	errExportTooLarge = errors.New("export exceeded the output bound")
	errExportCapacity = errors.New("too many recent exports; retry within the hour")
)

// boundedBuffer fails a write past the byte cap, which exec surfaces from
// Wait/Run.
type boundedBuffer struct {
	buf      bytes.Buffer
	limit    int64
	overflow bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if int64(b.buf.Len())+int64(len(p)) > b.limit {
		b.overflow = true
		return 0, errExportTooLarge
	}
	return b.buf.Write(p)
}

// export runs the definition's export argv for id and writes its stdout to a
// private file under gig's state home, returning the file's path.
func export(def *clis.Definition, id string) (string, error) {
	argv := clis.ChatArgv(def.Chat.Locate.Export, id)
	if len(argv) == 0 || argv[0] == "" {
		return "", fmt.Errorf("%s has an empty export command", def.Name)
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return "", fmt.Errorf("%s is not on PATH; install it to locate %s chats", argv[0], def.Name)
	}
	// The 15 s budget belongs to the exporter: it may use all of it, and the
	// same deadline bounds any outstanding pipe reads afterwards.
	deadline := time.Now().Add(exportTimeout)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	// The exporter runs in its own process group so a descendant cannot
	// outlive the deadline.
	proc.Isolate(cmd)
	cmd.WaitDelay = exportTimeout // backstop for a straggler that outlives the kill
	// A private pipe, not exec's copier goroutines: passing the write end as a
	// file hands the child the descriptor directly, and the read end is ours
	// to close at the deadline, so no background copier can retain the
	// descriptor or the output buffer past it.
	pr, pw, err := os.Pipe()
	if err != nil {
		return "", fmt.Errorf("%s export: %w", def.Name, err)
	}
	cmd.Stdout = pw
	cmd.Stderr = nil // the null device; stderr may echo the id, never printed
	out := &boundedBuffer{limit: exportMaxBytes}
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		return "", fmt.Errorf("%s export: %w", def.Name, err)
	}
	// The child holds its own duplicate of the write end.
	pw.Close()
	defer pr.Close() // a second close after an explicit one is harmless
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	readDone := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(out, pr)
		if copyErr != nil {
			// Past the bound: closing the read end stops the exporter's
			// writes (EPIPE) instead of letting it fill the pipe forever.
			pr.Close()
		}
		readDone <- copyErr
	}()
	var waitErr error
	select {
	case waitErr = <-waitDone:
		// The exporter exited; a descendant may still hold the write end, so
		// the same deadline bounds the drain.
		select {
		case <-readDone:
		case <-ctx.Done():
			// The budget is spent. The exporter has exited, but a same-group
			// descendant may hold the write end: signal the group as the other
			// deadline branch does, then close the read end at this same
			// deadline (no extra drain time after it).
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			pr.Close()
			<-readDone
			return "", fmt.Errorf("%s export timed out after %s", def.Name, exportTimeout)
		}
	case <-ctx.Done():
		// The budget is spent: kill the whole group and close the read end at
		// this same deadline, so neither the waiter nor the reader retains
		// the pipe past it.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		pr.Close()
		<-readDone
		return "", fmt.Errorf("%s export timed out after %s", def.Name, exportTimeout)
	}
	// The reader has finished, so the buffer is quiescent when the overflow
	// flag is read.
	if out.overflow {
		return "", errExportTooLarge
	}
	err = waitErr
	// The deadline is checked before the exit status: a killed exporter is a
	// timeout, not a missing chat.
	if errors.Is(err, context.DeadlineExceeded) {
		return "", fmt.Errorf("%s export timed out after %s", def.Name, exportTimeout)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return "", fmt.Errorf("%s export did not finish draining its output", def.Name)
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil && out.buf.Len() > 0:
		// proceed
	case errors.As(err, &exitErr), err == nil && out.buf.Len() == 0:
		return "", ErrNotFound
	default:
		return "", fmt.Errorf("%s export: %w", def.Name, err)
	}

	dir, err := ensureExportDir(def.Name)
	if err != nil {
		return "", err
	}
	lock, err := lockExportDir(dir)
	if err != nil {
		return "", err
	}
	defer unlockExportDir(lock)
	inGrace, err := prunePastGrace(dir, time.Now())
	if err != nil {
		return "", fmt.Errorf("reading the export dir: %w", err)
	}
	if inGrace >= exportCap {
		return "", errExportCapacity
	}
	return writeExport(dir, id, out.buf.Bytes())
}

// ensureExportDir creates the export directory chain private (0700 per
// component) and verifies every gig-owned component.
func ensureExportDir(cli string) (string, error) {
	return ensureStateSubdir("chats", cli)
}

// ensureStateSubdir creates a subdirectory chain under <state>/gig/ private
// (0700 per component) and verifies every gig-owned component: a symlink or a
// foreign-owned directory anywhere on the chain is refused, so nothing can
// redirect creation, pruning or writing outside the state home.
func ensureStateSubdir(parts ...string) (string, error) {
	state, err := config.StateDir()
	if err != nil {
		return "", err
	}
	root := filepath.Dir(state) // $XDG_STATE_HOME, or ~/.local/state
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	cur := root
	for _, part := range append([]string{filepath.Base(state)}, parts...) {
		cur = filepath.Join(cur, part)
		if err := ensureDirComponent(cur); err != nil {
			return "", err
		}
	}
	return cur, nil
}

// ensureDirComponent creates or verifies one directory on the chain. An
// existing component must be a real directory owned by us, and its owner
// permissions are normalized to 0700 so the inventory is always readable.
func ensureDirComponent(dir string) error {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		if mkErr := os.Mkdir(dir, 0o700); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
			return mkErr
		}
		// EEXIST means another exporter won the race; re-inspect what it made
		// with the same validation.
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("export dir %s is not a real directory — refusing to use it", dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("export dir %s is owned by uid %d — refusing to use it", dir, st.Uid)
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("tightening export dir perms: %w", err)
		}
	}
	return nil
}

// lockExportDir takes the cross-process flock that serializes prune-check-write.
// The lock is opened without following links: a pre-existing .lock symlink in
// a directory the person may have loosened would otherwise create or truncate
// a file outside the state home. The descriptor must then be a regular file
// owned by us before it is locked.
func lockExportDir(dir string) (*os.File, error) {
	path := filepath.Join(dir, ".lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.EMLINK) {
			return nil, fmt.Errorf("export lock %s is a symlink — refusing to use it", path)
		}
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("export lock %s is not a regular file — refusing to use it", path)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		f.Close()
		return nil, fmt.Errorf("export lock %s is owned by uid %d — refusing to use it", path, st.Uid)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func unlockExportDir(f *os.File) {
	syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	f.Close()
}

// prunePastGrace removes artifacts past their one-hour validity — exported
// chats and abandoned .export-* temporaries alike — and returns the in-grace
// count. A directory that cannot be read is an error, not an empty inventory.
func prunePastGrace(dir string, now time.Time) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	inGrace := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if filepath.Ext(name) != ".json" && !strings.HasPrefix(name, ".export-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return 0, fmt.Errorf("inspecting %s: %w", name, err)
		}
		if now.Sub(info.ModTime()) > exportGrace {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return 0, fmt.Errorf("removing %s: %w", name, err)
			}
			continue
		}
		inGrace++
	}
	return inGrace, nil
}

// writeExport writes data to <dir>/<id>.json race-safely: a CreateTemp
// sibling (0600, random name) then an atomic rename onto the target.
func writeExport(dir, id string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, ".export-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	target := filepath.Join(dir, id+".json")
	if err := os.Rename(tmpName, target); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	return target, nil
}
