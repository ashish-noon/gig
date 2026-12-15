package chats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sahil87/gig/internal/clis"
)

func loadShippedDef(t *testing.T, name string) *clis.Definition {
	t.Helper()
	s, err := clis.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Lookup(name)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func writeExecScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPrepareFork_DirectArgvID(t *testing.T) {
	def := loadShippedDef(t, "claude")
	id := "6f1c2a9e-0000-4000-8000-000000000001"
	args, err := PrepareFork(def, id, os.Environ())
	if err != nil {
		t.Fatalf("PrepareFork: %v", err)
	}
	want := []string{"--resume", id, "--fork-session"}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args = %v, want %v", args, want)
	}
}

func TestPrepareFork_GeminiSessionFilePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	id := "ca00a809-c515-436e-8e9b-6dcff500d131"
	chatPath := filepath.Join(home, ".gemini", "tmp", "proj", "chats", "session-2026-12-15T10-00-"+id[:8]+".jsonl")
	if err := os.MkdirAll(filepath.Dir(chatPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chatPath, []byte(`{"sessionId":"`+id+`","projectHash":"abc"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	def := loadShippedDef(t, "gemini")
	args, err := PrepareFork(def, id, os.Environ())
	if err != nil {
		t.Fatalf("PrepareFork(gemini): %v", err)
	}
	if len(args) != 2 || args[0] != "--session-file" || args[1] != chatPath {
		t.Errorf("args = %v, want [--session-file %s]", args, chatPath)
	}

	// Missing chat fails cleanly.
	_, err = PrepareFork(def, "00000000-0000-4000-8000-000000000000", os.Environ())
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing gemini chat err = %v, want not found", err)
	}
}

func TestPrepareFork_KimiCommandPattern(t *testing.T) {
	bin := t.TempDir()
	srcID := "session_551c4391-34fd-4364-9d5a-4a5fccf06d4b"
	dstID := "session_999c4391-34fd-4364-9d5a-4a5fccf06d99"
	writeExecScript(t, bin, "kimi", `
if [ "$1" = "fork" ] && [ "$2" = "`+srcID+`" ]; then
  printf 'Forked to `+dstID+` ("Fix bug") in 17ms\n'
  exit 0
fi
exit 1
`)
	t.Setenv("PATH", bin)
	def := loadShippedDef(t, "kimi")
	args, err := PrepareFork(def, srcID, os.Environ())
	if err != nil {
		t.Fatalf("PrepareFork(kimi): %v", err)
	}
	want := []string{"--session", dstID}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args = %v, want %v", args, want)
	}
}

func TestPrepareFork_OpencodeCommandJSON(t *testing.T) {
	bin := t.TempDir()
	srcID := "ses_000000000000AAAAAAAAAAAAAA"
	dstID := "ses_111111111111BBBBBBBBBBBBBB"
	writeExecScript(t, bin, "opencode", `
if [ "$1" = "api" ] && [ "$2" = "POST" ] && [ "$3" = "/api/session/`+srcID+`/fork" ] && [ "$4" = "--data" ] && [ "$5" = "{}" ]; then
  printf '{"data":{"id":"`+dstID+`","title":"Forked"}}\n'
  exit 0
fi
exit 1
`)
	t.Setenv("PATH", bin)
	def := loadShippedDef(t, "opencode")
	args, err := PrepareFork(def, srcID, os.Environ())
	if err != nil {
		t.Fatalf("PrepareFork(opencode): %v", err)
	}
	want := []string{"--session", dstID}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args = %v, want %v", args, want)
	}
}

func TestPrepareFork_CommandErrorsAndGuards(t *testing.T) {
	srcID := "session_551c4391-34fd-4364-9d5a-4a5fccf06d4b"
	cases := []struct {
		name    string
		script  string
		wantErr string
	}{
		{"nonzero exit", "echo boom >&2; exit 1\n", "failed"},
		{"no pattern match", "echo 'unexpected output'\n", "did not produce"},
		{"echoes source id", "echo 'Forked to " + srcID + " in 5ms'\n", "source"},
		{"invalid id rejected", "echo 'Forked to ../evil in 5ms'\n", "did not produce"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			writeExecScript(t, bin, "kimi", tc.script)
			t.Setenv("PATH", bin)
			def := loadShippedDef(t, "kimi")
			_, err := PrepareFork(def, srcID, os.Environ())
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), tc.wantErr) {
				t.Errorf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestPrepareFork_CopilotNativeClone(t *testing.T) {
	home := t.TempDir()
	copilotHome := filepath.Join(home, ".copilot")
	stateHome := filepath.Join(home, ".state")
	workDir := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COPILOT_HOME", copilotHome)
	t.Setenv("XDG_STATE_HOME", stateHome)

	origWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWd) })
	absWorkDir, _ := filepath.EvalSymlinks(workDir)
	if absWorkDir == "" {
		absWorkDir = workDir
	}

	srcID := "11111111-2222-4333-8444-555555555555"
	srcDir := filepath.Join(copilotHome, "session-state", srcID)
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcEvents := `{"type":"session.start","timestamp":"2026-12-15T10:00:00Z","data":{"sessionId":"` + srcID + `","context":{"cwd":"/old/repo"}}}` + "\n" +
		`{"type":"user.message","timestamp":"2026-12-15T10:00:01Z","data":{"content":"hello copilot"}}` + "\n"
	if err := os.WriteFile(filepath.Join(srcDir, "events.jsonl"), []byte(srcEvents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "workspace.yaml"), []byte("id: "+srcID+"\ncwd: /old/repo\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	def := loadShippedDef(t, "copilot")
	args, err := PrepareFork(def, srcID, os.Environ())
	if err != nil {
		t.Fatalf("PrepareFork(copilot): %v", err)
	}
	if len(args) != 1 || !strings.HasPrefix(args[0], "--resume=") {
		t.Fatalf("args = %v, want [--resume=<new-id>]", args)
	}
	newID := strings.TrimPrefix(args[0], "--resume=")
	if newID == srcID {
		t.Fatalf("newID equals srcID %q", srcID)
	}
	if err := CheckLocatorID(def, newID); err != nil {
		t.Fatalf("newID %q invalid: %v", newID, err)
	}

	// New session is immediately locatable with remapped sessionId and current cwd.
	loc, err := Locate(def, newID)
	if err != nil {
		t.Fatalf("Locate(newID): %v", err)
	}
	data, err := os.ReadFile(loc.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"sessionId":"`+newID+`"`) || !strings.Contains(string(data), "hello copilot") {
		t.Errorf("cloned events.jsonl unexpected:\n%s", string(data))
	}
	wsData, err := os.ReadFile(filepath.Join(filepath.Dir(loc.Path), "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wsData), "id: "+newID) || !strings.Contains(string(wsData), absWorkDir) {
		t.Errorf("cloned workspace.yaml unexpected:\n%s", string(wsData))
	}

	// Source session is untouched, and no snapshot bundle was created in state home.
	origData, _ := os.ReadFile(filepath.Join(srcDir, "events.jsonl"))
	if string(origData) != srcEvents {
		t.Errorf("source events.jsonl was modified")
	}
	if _, err := os.Stat(filepath.Join(stateHome, "gig", "exports")); !os.IsNotExist(err) {
		t.Errorf("native fork should not leave a snapshot bundle in exports/")
	}
}

func TestPrepareFork_NonForkableCLI(t *testing.T) {
	def := loadShippedDef(t, "agy")
	_, err := PrepareFork(def, "ec33ebf9-0cba-4100-8142-c61503f6c587", os.Environ())
	if err == nil || !strings.Contains(err.Error(), "cannot fork") {
		t.Errorf("err = %v, want cannot fork", err)
	}
}
