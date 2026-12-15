package chats

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestExportID_FormatAndValidation(t *testing.T) {
	re := regexp.MustCompile(`^[0-9]{6}-[0-9a-z]{6}$`)
	now := time.Date(2026, 12, 15, 23, 59, 0, 0, time.FixedZone("IST", 5*3600+1800))
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		id, err := GenerateExportID(now)
		if err != nil {
			t.Fatal(err)
		}
		if !re.MatchString(id) {
			t.Fatalf("generated id %q does not match YYMMDD-xxxxxx", id)
		}
		if !strings.HasPrefix(id, "261215-") {
			t.Errorf("id %q did not use UTC date 261215", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q in 50 runs", id)
		}
		seen[id] = true
		if err := CheckExportID(id); err != nil {
			t.Errorf("CheckExportID(%q) error = %v", id, err)
		}
	}
	for _, bad := range []string{"", "261215-ABC123", "261215-abc12", "261215-abc1234", "../261215-abc123", "261215_abc123", "/tmp/x"} {
		if err := CheckExportID(bad); err == nil {
			t.Errorf("CheckExportID(%q) succeeded, want error", bad)
		}
	}
}

func TestTranscript_EncodeDecodeRoundTrip(t *testing.T) {
	turns := []Turn{
		{
			Ts:    "2026-12-15T10:00:00Z",
			Role:  RoleUser,
			Parts: []Part{{Type: PartTypeText, Text: "read main.go"}},
		},
		{
			Ts:    "2026-12-15T10:00:02Z",
			Role:  RoleAssistant,
			Model: "claude-opus-4-6",
			Parts: []Part{
				{Type: PartTypeThinking, Text: "I should read main.go"},
				{Type: PartTypeToolUse, ID: "call_1", Name: "Read", Input: map[string]any{"path": "main.go", "limit": float64(50)}},
			},
		},
		{
			Ts:   "2026-12-15T10:00:03Z",
			Role: RoleUser,
			Parts: []Part{
				{Type: PartTypeToolResult, ToolUseID: "call_1", Name: "Read", Output: "package main\n", IsError: false},
			},
		},
	}
	data, err := EncodeTranscript(turns)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeTranscript(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	for i, tr := range got {
		if tr.Seq != i+1 {
			t.Errorf("turn[%d].Seq = %d, want %d", i, tr.Seq, i+1)
		}
	}
	if got[1].Parts[1].Name != "Read" || got[1].Parts[1].Input.(map[string]any)["path"] != "main.go" {
		t.Errorf("tool_use not preserved: %+v", got[1].Parts[1])
	}
	if got[2].Parts[0].ToolUseID != "call_1" || got[2].Parts[0].Output != "package main\n" {
		t.Errorf("tool_result not preserved: %+v", got[2].Parts[0])
	}
}

func TestBundle_SaveLoadListRemoveAndPermissions(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	turns := []Turn{
		{Ts: "2026-12-15T10:00:00Z", Role: RoleUser, Parts: []Part{{Type: PartTypeText, Text: "hi"}}},
		{Ts: "2026-12-15T10:00:05Z", Role: RoleAssistant, Model: "claude-opus-4-6", Parts: []Part{{Type: PartTypeText, Text: "hello"}}},
	}
	native := []NativeFile{{RelPath: "session.jsonl", Data: []byte(`{"type":"user"}` + "\n")}}
	origin := Origin{CLI: "claude", ID: "6f1c2a9e-0000-4000-8000-000000000001", Cwd: "/repo", Model: "claude-opus-4-6"}
	b, err := SaveBundle(SaveOptions{
		Origin:  origin,
		Turns:   turns,
		Native:  native,
		Summary: []byte("# Summary\nAll good.\n"),
		Now:     time.Date(2026, 12, 15, 15, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckExportID(b.Manifest.ID); err != nil {
		t.Fatalf("bad saved id %q: %v", b.Manifest.ID, err)
	}
	if b.Manifest.Schema != 1 || b.Manifest.TurnCount != 2 || !b.Manifest.HasNative || !b.Manifest.HasSummary || b.Manifest.Redacted {
		t.Errorf("manifest = %+v", b.Manifest)
	}
	// Permissions: 0700 dirs, 0600 files.
	info, err := os.Stat(b.Dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("bundle dir mode = %v, err=%v; want 0700", info.Mode().Perm(), err)
	}
	for _, rel := range []string{"manifest.yaml", "transcript.jsonl", "summary.md", filepath.Join("native", "session.jsonl")} {
		fi, err := os.Stat(filepath.Join(b.Dir, rel))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, err=%v; want 0600", rel, fi.Mode().Perm(), err)
		}
	}
	// Digest check.
	trBytes, err := os.ReadFile(filepath.Join(b.Dir, "transcript.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(trBytes)
	wantDigest := "sha256:" + hex.EncodeToString(sum[:])
	if b.Manifest.Digest != wantDigest {
		t.Errorf("digest = %q, want %q", b.Manifest.Digest, wantDigest)
	}

	loaded, err := LoadBundle(b.Manifest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Manifest.ID != b.Manifest.ID || loaded.Manifest.Digest != wantDigest {
		t.Errorf("loaded = %+v", loaded.Manifest)
	}

	list, err := ListBundles(20)
	if err != nil || len(list) != 1 || list[0].ID != b.Manifest.ID {
		t.Errorf("list = %+v, err=%v", list, err)
	}

	if _, err := RemoveBundle(b.Manifest.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBundle(b.Manifest.ID); err == nil {
		t.Error("LoadBundle succeeded after RemoveBundle")
	}
}

func TestBundle_SummaryValidation(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	turns := []Turn{{Role: RoleUser, Parts: []Part{{Type: PartTypeText, Text: "hi"}}}}
	origin := Origin{CLI: "claude", ID: "id1"}

	if _, err := ValidateSummary([]byte("   \n\t  ")); err == nil {
		t.Error("whitespace-only summary should fail")
	}
	if _, err := ValidateSummary([]byte{0xff, 0xfe, 0xfd}); err == nil {
		t.Error("invalid UTF-8 summary should fail")
	}
	if _, err := ValidateSummary(bytes.Repeat([]byte("a"), MaxSummaryBytes+1)); err == nil {
		t.Error("oversized summary should fail")
	}
	if _, err := SaveBundle(SaveOptions{Origin: origin, Turns: turns, Summary: []byte(" ")}); err == nil {
		t.Error("SaveBundle accepted empty summary")
	}
}

func TestBundle_SymlinkStateDirRefused(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stateHome := filepath.Join(base, "state")
	if err := os.MkdirAll(filepath.Join(stateHome, "gig"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, filepath.Join(stateHome, "gig", "exports")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", stateHome)

	if _, err := ExportsRoot(); err == nil {
		t.Error("ExportsRoot allowed a symlinked exports directory")
	}
}

func TestRedact_SecretsAcrossArtifacts(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	secretAWS := "AKIAIOSFODNN7EXAMPLE"
	secretGH := "ghp_1234567890abcdef1234567890abcdef1234"
	secretSK := "sk-ant-api03-abcdef1234567890abcdef"
	secretBearer := "Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig"
	secretPEM := "-----BEGIN RSA PRIVATE KEY-----\nMIIBOgIBAAJBALe\n-----END RSA PRIVATE KEY-----"
	secretAssign := "password=supersecretpass"

	turns := []Turn{
		{
			Role: RoleUser,
			Parts: []Part{{
				Type: PartTypeText,
				Text: strings.Join([]string{secretAWS, secretGH, secretSK, secretBearer, secretPEM, secretAssign}, "\n"),
			}},
		},
		{
			Role: RoleAssistant,
			Parts: []Part{{
				Type:  PartTypeToolUse,
				ID:    "t1",
				Name:  "Bash",
				Input: map[string]any{"cmd": "curl -H 'Authorization: " + secretBearer + "'"},
			}},
		},
	}
	nativeData := []byte(`{"text":"key=` + secretSK + ` aws=` + secretAWS + `"}` + "\n")
	b, err := SaveBundle(SaveOptions{
		Origin:  Origin{CLI: "claude", ID: "id1"},
		Turns:   turns,
		Native:  []NativeFile{{RelPath: "session.jsonl", Data: nativeData}},
		Summary: []byte("Used token " + secretGH),
		Redact:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !b.Manifest.Redacted {
		t.Error("expected manifest.redacted=true")
	}
	for _, rel := range []string{"transcript.jsonl", "summary.md", filepath.Join("native", "session.jsonl")} {
		data, err := os.ReadFile(filepath.Join(b.Dir, rel))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		for _, sec := range []string{secretAWS, secretGH, secretSK, "eyJhbGciOiJIUzI1NiJ9", "MIIBOgIBAAJBALe", "supersecretpass"} {
			if strings.Contains(text, sec) {
				t.Errorf("%s still contains secret %q:\n%s", rel, sec, text)
			}
		}
		if !strings.Contains(text, "[REDACTED]") {
			t.Errorf("%s missing [REDACTED] marker:\n%s", rel, text)
		}
	}
	// Ensure transcript.jsonl remains valid JSONL after redaction.
	trBytes, _ := os.ReadFile(filepath.Join(b.Dir, "transcript.jsonl"))
	if _, err := DecodeTranscript(trBytes); err != nil {
		t.Errorf("redacted transcript.jsonl invalid JSONL: %v", err)
	}
}

func TestArchive_PackUnpackAndSecurity(t *testing.T) {
	homeA := t.TempDir()
	t.Setenv("XDG_STATE_HOME", homeA)
	turns := []Turn{{Role: RoleUser, Parts: []Part{{Type: PartTypeText, Text: "hello world"}}}}
	b, err := SaveBundle(SaveOptions{
		Origin: Origin{CLI: "claude", ID: "id1"},
		Turns:  turns,
		Native: []NativeFile{{RelPath: "session.jsonl", Data: []byte(`{"a":1}` + "\n")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	tgz := filepath.Join(t.TempDir(), "bundle.tar.gz")
	if err := PackArchive(b.Dir, b.Manifest.ID, tgz); err != nil {
		t.Fatal(err)
	}

	// Unpack on machine B.
	homeB := t.TempDir()
	t.Setenv("XDG_STATE_HOME", homeB)
	got, reused, err := ImportExternalBundle(tgz)
	if err != nil {
		t.Fatal(err)
	}
	if reused || got.Manifest.ID != b.Manifest.ID || got.Manifest.Digest != b.Manifest.Digest {
		t.Errorf("ImportExternalBundle = %+v, reused=%v", got.Manifest, reused)
	}
	// Second import of identical archive reuses cleanly.
	got2, reused2, err := ImportExternalBundle(tgz)
	if err != nil || !reused2 || got2.Manifest.ID != b.Manifest.ID {
		t.Errorf("second import: err=%v reused=%v", err, reused2)
	}

	// Importing an external bundle directory also works.
	homeDir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", homeDir)
	gotDir, reusedDir, err := ImportExternalBundle(b.Dir)
	if err != nil || reusedDir || gotDir.Manifest.ID != b.Manifest.ID {
		t.Errorf("ImportExternalBundle(dir) = %+v reused=%v err=%v", gotDir.Manifest, reusedDir, err)
	}
	t.Setenv("XDG_STATE_HOME", homeB)

	// Collision with different digest refuses.
	otherTgz := filepath.Join(t.TempDir(), "collision.tar.gz")
	tamperedTranscript := `{"seq":1,"role":"user","parts":[{"type":"text","text":"tampered"}]}` + "\n"
	sum := sha256.Sum256([]byte(tamperedTranscript))
	tamperedManifest := "schema: 1\nid: " + b.Manifest.ID + "\nexported_at: 2026-12-15T10:00:00Z\norigin:\n  cli: claude\n  id: id1\nturn_count: 1\ndigest: sha256:" + hex.EncodeToString(sum[:]) + "\nredacted: false\nhas_native: false\nhas_summary: false\n"
	writeTarGz(t, otherTgz, []tarEntry{
		{name: b.Manifest.ID + "/", dir: true},
		{name: b.Manifest.ID + "/manifest.yaml", body: tamperedManifest},
		{name: b.Manifest.ID + "/transcript.jsonl", body: tamperedTranscript},
	})
	if _, _, err := ImportExternalBundle(otherTgz); err == nil {
		t.Error("expected collision error when same ID has different digest")
	}

	// Symlinked external sources (file or directory) must be refused consistently.
	symTgz := filepath.Join(t.TempDir(), "sym.tar.gz")
	if err := os.Symlink(tgz, symTgz); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ImportExternalBundle(symTgz); err == nil {
		t.Error("ImportExternalBundle allowed symlinked .tar.gz")
	}
	symDir := filepath.Join(t.TempDir(), "symdir")
	if err := os.Symlink(b.Dir, symDir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ImportExternalBundle(symDir); err == nil {
		t.Error("ImportExternalBundle allowed symlinked bundle directory")
	}

	// Malicious archives must all fail cleanly.
	for _, tc := range []struct {
		name    string
		entries []tarEntry
	}{
		{"traversal", []tarEntry{{name: b.Manifest.ID + "/../../etc/passwd", body: "x"}}},
		{"absolute", []tarEntry{{name: "/etc/passwd", body: "x"}}},
		{"symlink", []tarEntry{{name: "261215-aaaaaa/link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}}},
		{"digest mismatch", []tarEntry{
			{name: "261215-bbbbbb/manifest.yaml", body: "schema: 1\nid: 261215-bbbbbb\nexported_at: 2026-12-15T10:00:00Z\norigin:\n  cli: claude\n  id: id1\nturn_count: 1\ndigest: sha256:0000\nredacted: false\nhas_native: false\nhas_summary: false\n"},
			{name: "261215-bbbbbb/transcript.jsonl", body: "{\"seq\":1,\"role\":\"user\",\"parts\":[{\"type\":\"text\",\"text\":\"hi\"}]}\n"},
		}},
		{"bad id", []tarEntry{
			{name: "not-an-id/manifest.yaml", body: "schema: 1\nid: not-an-id\n"},
			{name: "not-an-id/transcript.jsonl", body: "{}"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			badTgz := filepath.Join(t.TempDir(), "bad.tar.gz")
			writeTarGz(t, badTgz, tc.entries)
			homeC := t.TempDir()
			t.Setenv("XDG_STATE_HOME", homeC)
			if _, _, err := ImportExternalBundle(badTgz); err == nil {
				t.Errorf("%s: expected error importing malicious archive", tc.name)
			}
		})
	}
}

type tarEntry struct {
	name     string
	body     string
	dir      bool
	typeflag byte
	linkname string
}

func writeTarGz(t *testing.T, path string, entries []tarEntry) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			if e.dir {
				tf = tar.TypeDir
			} else {
				tf = tar.TypeReg
			}
		}
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: tf,
			Mode:     0o600,
			Size:     int64(len(e.body)),
			Linkname: e.linkname,
		}
		if tf == tar.TypeDir {
			hdr.Mode = 0o700
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if tf == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyLookups_DoNotCreateExportsDir(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	if rows, err := ListBundles(20); err != nil || len(rows) != 0 {
		t.Fatalf("ListBundles on empty state = %+v, err=%v", rows, err)
	}
	if _, err := LoadBundle("261215-aaaaaa"); err == nil {
		t.Error("LoadBundle on empty state succeeded, want error")
	}
	if _, err := RemoveBundle("261215-aaaaaa"); err == nil {
		t.Error("RemoveBundle on empty state succeeded, want error")
	}
	if got := LookupParentExport("claude:id1"); got != "" {
		t.Errorf("LookupParentExport = %q, want empty", got)
	}

	exportsDir := filepath.Join(stateHome, "gig", "exports")
	if _, err := os.Stat(exportsDir); !os.IsNotExist(err) {
		t.Errorf("read-only lookup created %s (err=%v)", exportsDir, err)
	}
}

func TestLineage_RecordAndLookupFailOpen(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)

	if got := LookupParentExport("codex:uuid1"); got != "" {
		t.Errorf("empty store gave %q, want empty", got)
	}
	if err := RecordLineage("codex:uuid1", "261215-aaaaaa", time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := RecordLineage("codex:uuid1", "261215-bbbbbb", time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if got := LookupParentExport("codex:uuid1"); got != "261215-bbbbbb" {
		t.Errorf("LookupParentExport = %q, want newest 261215-bbbbbb", got)
	}
	// Corrupt lines in .lineage.jsonl must fail open without losing valid lines.
	root, err := ExportsRoot()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(root, LineageFileName), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("not-json\n{\"chat\":\"codex:uuid1\",\"export_id\":\"bad\"}\n")
	f.Close()

	if got := LookupParentExport("codex:uuid1"); got != "261215-bbbbbb" {
		t.Errorf("with corrupt trailing lines, LookupParentExport = %q, want 261215-bbbbbb", got)
	}
}
