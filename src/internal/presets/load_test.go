package presets

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func load(t *testing.T, root, cwd string) *Set {
	t.Helper()
	s, err := Load(root, cwd)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func hasWarning(s *Set, fragments ...string) bool {
	for _, w := range s.Warnings {
		ok := true
		for _, f := range fragments {
			ok = ok && strings.Contains(w, f)
		}
		if ok {
			return true
		}
	}
	return false
}

func TestLoad_ShippedPresets(t *testing.T) {
	s := load(t, t.TempDir(), t.TempDir())
	if got := strings.Join(s.Names(), " "); got != "antigravity claude claude-codex-kimi codex opencode-muse pi-gemini" {
		t.Errorf("names = %s", got)
	}
	want := map[string]struct {
		extends string
		roles   map[string]RolePick
	}{
		"antigravity": {
			"",
			map[string]RolePick{
				"session":      {CLI: "agy", Model: "gemini-4-neon", Effort: "high"},
				"orchestrator": {CLI: "agy", Model: "gemini-4-hydrogen", Effort: "medium"},
				"worker":       {CLI: "agy", Model: "gemini-4-hydrogen", Effort: "high"},
				"review":       {CLI: "agy", Model: "gemini-4-neon", Effort: "high"},
				"fast":         {CLI: "agy", Model: "gemini-3.8-flash", Effort: "low"},
			},
		},
		"claude":            {"", map[string]RolePick{"session": {CLI: "claude"}, "worker": {CLI: "claude"}}},
		"codex":             {"", map[string]RolePick{"session": {CLI: "codex"}, "worker": {CLI: "codex"}}},
		"claude-codex-kimi": {"claude", map[string]RolePick{"worker": {CLI: "codex"}, "fast": {CLI: "kimi"}}},
		"pi-gemini": {
			"",
			map[string]RolePick{
				"session":      {CLI: "pi", Model: "google-vertex/gemini-4-neon", Effort: "high"},
				"orchestrator": {CLI: "pi", Model: "google-vertex/gemini-4-hydrogen", Effort: "medium"},
				"worker":       {CLI: "pi", Model: "google-vertex/gemini-4-hydrogen", Effort: "high"},
				"review":       {CLI: "pi", Model: "google-vertex/gemini-4-neon", Effort: "high"},
				"fast":         {CLI: "pi", Model: "google-vertex/gemini-3.8-flash", Effort: "low"},
			},
		},
		"opencode-muse": {
			"",
			map[string]RolePick{
				"session":      {CLI: "opencode", Model: "openrouter/meta/muse-spark-1.3"},
				"orchestrator": {CLI: "opencode", Model: "openrouter/meta/muse-spark-1.3"},
				"worker":       {CLI: "opencode", Model: "openrouter/meta/muse-spark-1.3"},
				"review":       {CLI: "opencode", Model: "openrouter/meta/muse-spark-1.3"},
				"fast":         {CLI: "opencode", Model: "openrouter/meta/muse-glimmer-30b"},
			},
		},
	}
	for name, w := range want {
		e, ok := s.Entry(name)
		if !ok || e.Source != SourceShipped || e.Path != "" || e.Preset.Extends != w.extends || e.Preset.Description == "" {
			t.Errorf("%s = %+v", name, e)
			continue
		}
		for role, pick := range w.roles {
			if e.Preset.Roles[role] != pick || len(e.Preset.Roles) != len(w.roles) {
				t.Errorf("%s roles = %+v", name, e.Preset.Roles)
			}
		}
	}
	flat, _ := s.Lookup("claude-codex-kimi")
	if flat.Roles["session"].CLI != "claude" || flat.Roles["worker"].CLI != "codex" || flat.Roles["fast"].CLI != "kimi" {
		t.Errorf("claude-codex-kimi flattened = %+v", flat)
	}
	if len(s.Warnings) != 0 {
		t.Errorf("warnings = %v", s.Warnings)
	}
}

func TestLoad_PrecedenceReservedNamesAndWarnings(t *testing.T) {
	root, repo := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "")
	userTeam := writeFile(t, filepath.Join(root, "presets", "team.yaml"), "description: user\n")
	userClaude := writeFile(t, filepath.Join(root, "presets", "claude.yaml"), "description: nope\n")
	userAntigravity := writeFile(t, filepath.Join(root, "presets", "antigravity.yaml"), "description: nope\n")
	userPiGemini := writeFile(t, filepath.Join(root, "presets", "pi-gemini.yaml"), "description: nope\n")
	bad := writeFile(t, filepath.Join(root, "presets", "bad.yaml"), "colour: red\n")
	gig := writeFile(t, filepath.Join(repo, "gig.yaml"), `preset: team
foo: 1
presets:
  team: { description: repo }
  solo: { description: repo solo }
  codex: { description: nope }
  claude-codex-kimi: { description: nope }
  opencode-muse: { description: nope }
  broken: { colour: red }
`)
	s := load(t, root, repo)

	if e, _ := s.Entry("team"); e.Source != SourceUser || e.Path != userTeam || e.Preset.Description != "user" {
		t.Errorf("team = %+v, want the user's", e)
	}
	if e, _ := s.Entry("solo"); e.Source != SourceRepo || e.Path != gig {
		t.Errorf("solo = %+v", e)
	}
	for _, name := range []string{"antigravity", "claude", "claude-codex-kimi", "codex", "opencode-muse", "pi-gemini"} {
		if e, _ := s.Entry(name); e.Source != SourceShipped {
			t.Errorf("%s = %+v, want shipped", name, e)
		}
	}
	for _, name := range []string{"bad", "broken"} {
		if _, ok := s.Entry(name); ok {
			t.Errorf("%s must not load", name)
		}
	}
	if s.Repo.Path != gig || s.Repo.Preset != "team" {
		t.Errorf("repo = %+v", s.Repo)
	}
	for _, frags := range [][]string{
		{`preset "claude" in ` + userClaude + ` ignored: shipped presets cannot be redefined`},
		{`preset "antigravity" in ` + userAntigravity + ` ignored: shipped presets cannot be redefined`},
		{`preset "pi-gemini" in ` + userPiGemini + ` ignored: shipped presets cannot be redefined`},
		{`preset "codex" in ` + gig + ` ignored: shipped presets cannot be redefined`},
		{`preset "claude-codex-kimi" in ` + gig + ` ignored: shipped presets cannot be redefined`},
		{`preset "opencode-muse" in ` + gig + ` ignored: shipped presets cannot be redefined`},
		{bad, `unknown key "colour"`},
		{gig + `: key "foo" ignored`},
		{`skipping preset "broken" in ` + gig},
	} {
		if !hasWarning(s, frags...) {
			t.Errorf("missing warning %v in %v", frags, s.Warnings)
		}
	}
}

func TestLoad_UnusablePresetsAreUndefinedWithAWarning(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "presets", "a.yaml"), "extends: b\n")
	writeFile(t, filepath.Join(root, "presets", "b.yaml"), "extends: a\n")
	writeFile(t, filepath.Join(root, "presets", "orphan.yaml"), "extends: ghost\n")
	writeFile(t, filepath.Join(root, "presets", "kid.yaml"), "extends: orphan\n")
	s := load(t, root, t.TempDir())
	for _, name := range []string{"a", "b", "orphan", "kid"} {
		if _, ok := s.Lookup(name); ok {
			t.Errorf("%s must be unusable", name)
		}
	}
	if !hasWarning(s, `preset "a"`, "cycle") || !hasWarning(s, `preset "orphan"`, "ghost") || !hasWarning(s, `preset "kid"`, "ghost") {
		t.Errorf("warnings = %v", s.Warnings)
	}
	if err := s.UnknownError("a"); err.Error() != `unknown preset "a" (known: antigravity, claude, claude-codex-kimi, codex, opencode-muse, pi-gemini)` {
		t.Errorf("err = %v", err)
	}
}

func TestSet_UnknownErrorSuggestsUsablePreset(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "presets", "claude-codex-ki.yaml"), "extends: missing\n")
	s := load(t, root, t.TempDir())
	const want = `unknown preset "claude-codex-kim"; did you mean "claude-codex-kimi"? (known: antigravity, claude, claude-codex-kimi, codex, opencode-muse, pi-gemini)`
	if got := s.UnknownError("claude-codex-kim").Error(); got != want {
		t.Errorf("UnknownError = %q, want %q", got, want)
	}
}

func TestLoad_FileNameRules(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "presets")
	writeFile(t, filepath.Join(dir, "Bad Name.yaml"), "description: x\n")
	writeFile(t, filepath.Join(dir, "notes.txt"), "ignored")
	writeFile(t, filepath.Join(dir, ".gig-tmp-123"), "ignored")
	if err := os.MkdirAll(filepath.Join(dir, "sub.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := load(t, root, t.TempDir())
	if len(s.Names()) != 6 || len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "not a valid preset name") {
		t.Errorf("names %v, warnings %v", s.Names(), s.Warnings)
	}
}

func TestFindRepoFile(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// top/gig.yaml (outside) / repo/.git / repo/gig.yaml / repo/a/gig.yaml / repo/a/b
	writeFile(t, filepath.Join(top, "gig.yaml"), "")
	repo := filepath.Join(top, "repo")
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "")
	writeFile(t, filepath.Join(repo, "gig.yaml"), "")
	writeFile(t, filepath.Join(repo, "a", "gig.yaml"), "")
	writeFile(t, filepath.Join(repo, "a", "b", "x"), "")
	plain := filepath.Join(top, "plain")
	writeFile(t, filepath.Join(plain, "sub", "x"), "")

	cases := map[string]string{
		filepath.Join(repo, "a", "b"): filepath.Join(repo, "a", "gig.yaml"), // nearest wins
		filepath.Join(repo, "a"):      filepath.Join(repo, "a", "gig.yaml"),
		repo:                          filepath.Join(repo, "gig.yaml"), // the top level itself counts
		top:                           filepath.Join(top, "gig.yaml"),  // not in a repo: cwd itself
		filepath.Join(plain, "sub"):   "",                              // not in a repo: parents are not read
		plain:                         "",
		filepath.Join(top, "missing"): "", // a directory that does not exist
	}
	for cwd, want := range cases {
		if got := FindRepoFile(cwd); got != want {
			t.Errorf("FindRepoFile(%s) = %q, want %q", cwd, got, want)
		}
	}
	// Stopping at the top level: a gig.yaml above it is not reached.
	writeFile(t, filepath.Join(repo, "c", "x"), "")
	if err := os.Remove(filepath.Join(repo, "gig.yaml")); err != nil {
		t.Fatal(err)
	}
	if got := FindRepoFile(filepath.Join(repo, "c")); got != "" {
		t.Errorf("FindRepoFile = %q, want none: %s/gig.yaml is above the git top level", got, top)
	}
	// A .git file (a worktree) marks a top level too.
	wt := filepath.Join(top, "wt")
	writeFile(t, filepath.Join(wt, ".git"), "gitdir: /elsewhere\n")
	if got := FindRepoFile(wt); got != "" {
		t.Errorf("FindRepoFile(worktree) = %q", got)
	}
}

func TestLoad_RepoFileProblems(t *testing.T) {
	cases := map[string]string{
		"invalid YAML": "preset: [unclosed\n",
		"not a map":    "- a\n",
		"bad presets":  "presets: 5\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			repo := t.TempDir()
			writeFile(t, filepath.Join(repo, "gig.yaml"), body)
			s := load(t, t.TempDir(), repo)
			if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "gig.yaml") || s.Repo.Path == "" {
				t.Errorf("warnings %v, repo %+v", s.Warnings, s.Repo)
			}
			if len(s.Names()) != 6 {
				t.Errorf("names = %v", s.Names())
			}
		})
	}
}

func TestSet_ListingsMarkTheMachineDefault(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "config.yaml"), "preset: codex\n")
	writeFile(t, filepath.Join(root, "presets", "mine.yaml"), "description: mine\n")
	s := load(t, root, t.TempDir())
	var defaults []string
	for _, l := range s.Listings() {
		if l.Default {
			defaults = append(defaults, l.Name)
		}
		if (l.Path != "") != (l.Source == SourceUser) {
			t.Errorf("%s: path %q for source %s", l.Name, l.Path, l.Source)
		}
	}
	if len(defaults) != 1 || defaults[0] != "codex" {
		t.Errorf("defaults = %v", defaults)
	}
	e, _ := s.Entry("claude")
	if v := e.View(false); v.Roles == nil {
		t.Error("View.Roles must be an object, never null")
	}
}

// R6: the user presets whose own roles assign a role, by name; shipped and
// repo presets are not the user's to be warned about.
func TestSet_UserPresetsAssigning(t *testing.T) {
	root, cwd := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(root, "presets", "b.yaml"), "roles:\n  triage: { cli: codex }\n")
	writeFile(t, filepath.Join(root, "presets", "a.yaml"), "roles:\n  triage: { model: m }\n  worker: { cli: codex }\n")
	writeFile(t, filepath.Join(root, "presets", "c.yaml"), "roles:\n  worker: { cli: codex }\n")
	s := load(t, root, cwd)
	if got := s.UserPresetsAssigning("triage"); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("triage: %v, want [a b]", got)
	}
	if got := s.UserPresetsAssigning("ghost"); len(got) != 0 {
		t.Errorf("ghost: %v", got)
	}
	if got := s.UserPresetsAssigning("worker"); !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Errorf("worker: %v (the shipped presets must not count)", got)
	}
}
