package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const copilotID = "11111111-2222-4333-8444-555555555555"

func TestWho_NativeForkIsPureForAllForkableCLIs(t *testing.T) {
	cases := []struct {
		cli      string
		id       string
		wantTail []string
	}{
		{"claude", claudeID, []string{"--resume", claudeID, "--fork-session"}},
		{"codex", codexID, []string{"fork", codexID}},
		{"pi", claudeID, []string{"--fork", claudeID}},
		{"gemini", geminiID, []string{"--session-file", "{path}"}},
		{"kimi", kimiID, []string{"--session", "{id}"}},
		{"opencode", opencodeID, []string{"--session", "{id}"}},
		{"copilot", copilotID, []string{"--resume={id}"}},
	}
	for _, tc := range cases {
		t.Run(tc.cli, func(t *testing.T) {
			// Isolated empty HOME and PATH: `gig who --fork` must succeed without
			// touching chat stores or executing any agent CLI (Constitution III).
			home := t.TempDir()
			o := opts{home: home, env: []string{"PATH=" + t.TempDir()}}
			env, r := whoJSON(t, o, "session", "--fork", tc.cli+":"+tc.id)
			if r.exit != 0 {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			got := env.Result
			if got.CLI != tc.cli || got.Chat != tc.cli+":"+tc.id {
				t.Fatalf("cli/chat = %q/%q", got.CLI, got.Chat)
			}
			if !got.Can.Fork {
				t.Errorf("%s: can.fork = false, want true", tc.cli)
			}
			n := len(got.Command.Start)
			m := len(tc.wantTail)
			if n < m || !reflect.DeepEqual(got.Command.Start[n-m:], tc.wantTail) {
				t.Errorf("%s: start = %v, want tail %v", tc.cli, got.Command.Start, tc.wantTail)
			}
		})
	}
}

func TestStart_ForkKimiRunsNativeForkThenResumes(t *testing.T) {
	f := newFake(t)
	newID := "session_999c4391-34fd-4364-9d5a-4a5fccf06d99"
	// Install a fake kimi that handles `kimi fork <id>` and records the final exec.
	script := `#!/bin/sh
if [ "$1" = "fork" ] && [ "$2" = "` + kimiID + `" ]; then
  printf 'Forked to ` + newID + ` ("Branch") in 9ms\n'
  exit 0
fi
rec="$GIG_FAKE_REC"
: > "$rec/argv"
for a in "$@"; do printf '%s\0' "$a" >> "$rec/argv"; done
exit 0
`
	if err := os.WriteFile(filepath.Join(f.bin, "kimi"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := runEnv(t, f.opts(), "start", "--fork", "kimi:"+kimiID, "--", "--extra")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	argv := f.argv()
	wantTail := []string{"--session", newID, "--extra"}
	if len(argv) < len(wantTail) || !reflect.DeepEqual(argv[len(argv)-len(wantTail):], wantTail) {
		t.Errorf("kimi argv = %v, want tail %v", argv, wantTail)
	}
}

func TestStart_ForkOpencodeCallsNativeAPIThenResumes(t *testing.T) {
	f := newFake(t)
	newID := "ses_111111111111BBBBBBBBBBBBBB"
	script := `#!/bin/sh
if [ "$1" = "api" ] && [ "$2" = "POST" ] && [ "$3" = "/api/session/` + opencodeID + `/fork" ] && [ "$4" = "--data" ] && [ "$5" = "{}" ]; then
  printf '{"data":{"id":"` + newID + `"}}\n'
  exit 0
fi
rec="$GIG_FAKE_REC"
: > "$rec/argv"
for a in "$@"; do printf '%s\0' "$a" >> "$rec/argv"; done
exit 0
`
	if err := os.WriteFile(filepath.Join(f.bin, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := runEnv(t, f.opts(), "start", "--fork", "opencode:"+opencodeID)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	argv := f.argv()
	wantTail := []string{"--session", newID}
	if len(argv) < len(wantTail) || !reflect.DeepEqual(argv[len(argv)-len(wantTail):], wantTail) {
		t.Errorf("opencode argv = %v, want tail %v", argv, wantTail)
	}
}

func TestStart_ForkCopilotClonesNativeSessionThenResumes(t *testing.T) {
	f := newFake(t)
	f.agent("copilot")
	copilotHome := filepath.Join(f.home, ".copilot")
	srcDir := filepath.Join(copilotHome, "session-state", copilotID)
	mkdir(t, srcDir)
	writeFile(t, filepath.Join(srcDir, "events.jsonl"),
		`{"type":"session.start","timestamp":"2026-12-15T10:00:00Z","data":{"sessionId":"`+copilotID+`","context":{"cwd":"/old/dir"}}}`+"\n")
	writeFile(t, filepath.Join(srcDir, "workspace.yaml"), "id: "+copilotID+"\ncwd: /old/dir\n")

	r := runEnv(t, f.opts("COPILOT_HOME="+copilotHome), "start", "--fork", "copilot:"+copilotID)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	argv := f.argv()
	if len(argv) == 0 || !strings.HasPrefix(argv[len(argv)-1], "--resume=") {
		t.Fatalf("copilot argv = %v, want ending with --resume=<new-id>", argv)
	}
	newID := strings.TrimPrefix(argv[len(argv)-1], "--resume=")
	if newID == "" || newID == copilotID {
		t.Fatalf("newID = %q, want fresh uuid distinct from %q", newID, copilotID)
	}
	if _, err := os.Stat(filepath.Join(copilotHome, "session-state", newID, "events.jsonl")); err != nil {
		t.Errorf("cloned copilot events.jsonl missing: %v", err)
	}
}

func TestStart_ForkCopilotMissingBinaryDoesNotClone(t *testing.T) {
	home := t.TempDir()
	copilotHome := filepath.Join(home, ".copilot")
	srcDir := filepath.Join(copilotHome, "session-state", copilotID)
	mkdir(t, srcDir)
	writeFile(t, filepath.Join(srcDir, "events.jsonl"),
		`{"type":"session.start","data":{"sessionId":"`+copilotID+`","context":{"cwd":"/old"}}}`+"\n")

	r := runEnv(t, opts{home: home, env: []string{"PATH=" + t.TempDir(), "COPILOT_HOME=" + copilotHome}},
		"start", "--fork", "copilot:"+copilotID)
	if r.exit != 1 {
		t.Fatalf("exit %d, want 1 (binary missing)", r.exit)
	}
	entries, err := os.ReadDir(filepath.Join(copilotHome, "session-state"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != copilotID {
		t.Errorf("session-state mutated before binary check: %v", entries)
	}
}

func TestStart_ForkAndResumeGemini(t *testing.T) {
	f := newFake(t)
	f.agent("gemini")
	chatPath := filepath.Join(f.home, ".gemini", "tmp", "proj", "chats", "session-2026-12-15T10-00-"+geminiID[:8]+".jsonl")
	mkdir(t, filepath.Dir(chatPath))
	writeFile(t, chatPath, `{"sessionId":"`+geminiID+`","projectHash":"abc"}`+"\n")

	// Resume passes --resume <id>.
	r := runEnv(t, f.opts(), "start", "--resume", "gemini:"+geminiID)
	if r.exit != 0 {
		t.Fatalf("resume exit %d, stderr %q", r.exit, r.stderr)
	}
	argv := f.argv()
	wantResume := []string{"--resume", geminiID}
	if len(argv) < 2 || !reflect.DeepEqual(argv[len(argv)-2:], wantResume) {
		t.Errorf("gemini resume argv = %v, want tail %v", argv, wantResume)
	}

	// Fork locates the session file and passes --session-file <path>.
	r = runEnv(t, f.opts(), "start", "--fork", "gemini:"+geminiID)
	if r.exit != 0 {
		t.Fatalf("fork exit %d, stderr %q", r.exit, r.stderr)
	}
	argv = f.argv()
	wantFork := []string{"--session-file", chatPath}
	if len(argv) < 2 || !reflect.DeepEqual(argv[len(argv)-2:], wantFork) {
		t.Errorf("gemini fork argv = %v, want tail %v", argv, wantFork)
	}
}
