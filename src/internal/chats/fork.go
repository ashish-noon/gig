package chats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/proc"
)

const (
	// forkCreateTimeout bounds a pre-launch fork command and its descendants.
	forkCreateTimeout = 15 * time.Second
	// forkCreateMaxBytes bounds the stdout captured from a pre-launch fork command.
	forkCreateMaxBytes = 1 << 20
)

// PrepareFork materializes a native fork for def and source chat id and returns
// the final arguments to append to the CLI's start command.
//
// Three native mechanisms are supported, selected by definition data:
//  1. Direct chat.fork with {id}: pure substitution, no I/O.
//  2. File-based chat.fork with {path}: locates the source session file via
//     chat.locate and substitutes {path}.
//  3. Two-step chat.fork_create: runs the CLI's own fork command (argv +
//     id_pattern/id_json) or clones the native session store (reader), validates
//     the newly created id, and returns chat.resume substituted with it.
func PrepareFork(def *clis.Definition, id string, environ []string) ([]string, error) {
	if def == nil {
		return nil, errors.New("CLI definition is required")
	}
	if err := CheckLocatorID(def, id); err != nil {
		return nil, err
	}
	if def.Chat == nil || !def.Can.Fork {
		return nil, fmt.Errorf("%s cannot fork a chat (no chat.fork or chat.fork_create in its definition)", def.Name)
	}
	if len(def.Chat.Fork) > 0 {
		if clis.HasPlaceholder(def.Chat.Fork, clis.PlaceholderPath) {
			loc, err := Locate(def, id)
			if err != nil {
				return nil, err
			}
			return clis.ChatArgvPath(def.Chat.Fork, loc.Path), nil
		}
		return clis.ChatArgv(def.Chat.Fork, id), nil
	}
	fc := def.Chat.ForkCreate
	if !fc.Configured() || len(def.Chat.Resume) == 0 {
		return nil, fmt.Errorf("%s cannot fork a chat (no chat.fork or chat.fork_create in its definition)", def.Name)
	}
	var (
		newID string
		err   error
	)
	if fc.Reader != "" {
		newID, err = cloneNativeForFork(def, id, fc.Reader)
	} else {
		newID, err = runForkCreateCommand(def, id, fc, environ)
	}
	if err != nil {
		return nil, err
	}
	if newID == id {
		return nil, fmt.Errorf("fork for %s returned the source chat id %q", def.Name, id)
	}
	if err := CheckLocatorID(def, newID); err != nil {
		return nil, fmt.Errorf("fork for %s did not produce a valid chat id", def.Name)
	}
	return clis.ChatArgv(def.Chat.Resume, newID), nil
}

// cloneNativeForFork locates the source chat file and atomically clones it into
// the target CLI's native store under a freshly minted UUIDv4 and current cwd.
func cloneNativeForFork(def *clis.Definition, id, reader string) (string, error) {
	writer, ok := importWriters[reader]
	if !ok {
		return "", fmt.Errorf("%s cannot fork natively (unknown reader %q)", def.Name, reader)
	}
	loc, err := Locate(def, id)
	if err != nil {
		return "", err
	}
	cwd, err := resolveImportCwd("")
	if err != nil {
		return "", err
	}
	newID, err := newUUIDv4()
	if err != nil {
		return "", err
	}
	if _, err := writer.CloneNativeFile(loc.Path, newID, cwd, time.Now().UTC()); err != nil {
		return "", fmt.Errorf("fork %s:%s: %w", def.Name, id, err)
	}
	return newID, nil
}

// runForkCreateCommand executes def.Chat.ForkCreate.Argv directly (no shell)
// with a bounded timeout and stdout cap, then extracts the forked chat id.
func runForkCreateCommand(def *clis.Definition, id string, fc *clis.ChatForkCreate, environ []string) (string, error) {
	argv := clis.ChatArgv(fc.Argv, id)
	if len(argv) == 0 || argv[0] == "" {
		return "", fmt.Errorf("%s has an empty fork_create command", def.Name)
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return "", fmt.Errorf("%s is not on PATH; install it to fork %s chats", argv[0], def.Name)
	}
	stdout, err := execBounded(def.Name+" fork", argv, environ, forkCreateTimeout, forkCreateMaxBytes)
	if err != nil {
		return "", err
	}
	newID, err := extractForkID(fc, stdout)
	if err != nil {
		return "", fmt.Errorf("fork command for %s did not produce a valid chat id: %w", def.Name, err)
	}
	return newID, nil
}

// execBounded runs argv directly in an isolated process group with a strict
// timeout and stdout byte cap. Stderr is discarded so conversation text never
// leaks into gig diagnostics (Constitution VII).
func execBounded(label string, argv, environ []string, timeout time.Duration, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if len(environ) > 0 {
		cmd.Env = environ
	}
	proc.Isolate(cmd)
	cmd.WaitDelay = timeout
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	cmd.Stdout = pw
	cmd.Stderr = nil
	out := &boundedBuffer{limit: maxBytes}
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	pw.Close()
	defer pr.Close()
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	readDone := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(out, pr)
		if copyErr != nil {
			pr.Close()
		}
		readDone <- copyErr
	}()
	var waitErr error
	select {
	case waitErr = <-waitDone:
		select {
		case <-readDone:
		case <-ctx.Done():
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			pr.Close()
			<-readDone
			return nil, fmt.Errorf("%s timed out after %s", label, timeout)
		}
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		pr.Close()
		<-readDone
		return nil, fmt.Errorf("%s timed out after %s", label, timeout)
	}
	if out.overflow {
		return nil, fmt.Errorf("%s exceeded output bound", label)
	}
	if errors.Is(waitErr, context.DeadlineExceeded) {
		return nil, fmt.Errorf("%s timed out after %s", label, timeout)
	}
	if waitErr != nil {
		return nil, fmt.Errorf("%s failed: %w", label, waitErr)
	}
	return out.buf.Bytes(), nil
}

func extractForkID(fc *clis.ChatForkCreate, stdout []byte) (string, error) {
	if fc.IDPattern != "" {
		re, err := regexp.Compile(fc.IDPattern)
		if err != nil {
			return "", err
		}
		m := re.FindSubmatch(stdout)
		if len(m) < 2 || len(m[1]) == 0 {
			return "", errors.New("pattern did not match output")
		}
		return strings.TrimSpace(string(m[1])), nil
	}
	var doc any
	if err := json.Unmarshal(stdout, &doc); err != nil {
		return "", fmt.Errorf("invalid JSON output: %w", err)
	}
	cur := doc
	for _, seg := range strings.Split(fc.IDJSON, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return "", fmt.Errorf("missing JSON field %q", seg)
		}
		cur, ok = obj[seg]
		if !ok {
			return "", fmt.Errorf("missing JSON field %q", seg)
		}
	}
	id, ok := cur.(string)
	if !ok || strings.TrimSpace(id) == "" {
		return "", fmt.Errorf("JSON path %q is not a non-empty string", fc.IDJSON)
	}
	return strings.TrimSpace(id), nil
}
