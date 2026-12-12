package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// presetEntry mirrors one `gig preset ls --json` element and `show`'s result.
type presetEntry struct {
	Name        string                       `json:"name"`
	Source      string                       `json:"source"`
	Path        string                       `json:"path"`
	Default     bool                         `json:"default"`
	Builtin     *bool                        `json:"builtin"`
	Description string                       `json:"description"`
	Extends     string                       `json:"extends"`
	Roles       map[string]map[string]string `json:"roles"`
}

// presetEnvelope is the success envelope of a `gig preset` command.
type presetEnvelope struct {
	Schema   int             `json:"schema"`
	Result   json.RawMessage `json:"result"`
	Sources  json.RawMessage `json:"sources"`
	Warnings []string        `json:"warnings"`
}

// presetOK runs `gig preset <args> --json`, requires exit 0 and returns the envelope.
func presetOK(t *testing.T, o opts, args ...string) (presetEnvelope, result) {
	t.Helper()
	r := runEnv(t, o, append(append([]string{"preset"}, args...), "--json")...)
	if r.exit != 0 {
		t.Fatalf("gig preset %v: exit %d, stderr %q, stdout %q", args, r.exit, r.stderr, r.stdout)
	}
	var env presetEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("gig preset %v: stdout is not one JSON object: %v\n%s", args, err, r.stdout)
	}
	if env.Schema != 1 || env.Sources != nil || env.Warnings == nil {
		t.Errorf("gig preset %v: envelope = %s; want schema 1, no sources, warnings array", args, r.stdout)
	}
	return env, r
}

func lsJSON(t *testing.T, o opts) ([]presetEntry, presetEnvelope) {
	t.Helper()
	env, _ := presetOK(t, o, "ls")
	var list []presetEntry
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatalf("ls result is not an array of presets: %v\n%s", err, env.Result)
	}
	return list, env
}

func showJSON(t *testing.T, o opts, args ...string) presetEntry {
	t.Helper()
	env, _ := presetOK(t, o, append([]string{"show"}, args...)...)
	var e presetEntry
	if err := json.Unmarshal(env.Result, &e); err != nil {
		t.Fatalf("show result: %v\n%s", err, env.Result)
	}
	return e
}

func findPreset(list []presetEntry, name string) *presetEntry {
	for i := range list {
		if list[i].Name == name {
			return &list[i]
		}
	}
	return nil
}

// fail runs a command that must fail with the given exit code and leave
// stdout empty; it returns the result for message checks.
func fail(t *testing.T, o opts, exit int, args ...string) result {
	t.Helper()
	r := runEnv(t, o, args...)
	if r.exit != exit || r.stdout != "" || r.stderr == "" {
		t.Fatalf("gig %v: exit %d, stdout %q, stderr %q; want exit %d, stderr only", args, r.exit, r.stdout, r.stderr, exit)
	}
	return r
}

// readYAML parses a preset or config file into a generic map.
func readYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &m); err != nil {
		t.Fatalf("%s is not valid YAML: %v", path, err)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m
}

// dirFiles lists the file names in dir (empty when it does not exist).
func dirFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func oneLine(t *testing.T, out string) {
	t.Helper()
	if strings.Count(strings.TrimRight(out, "\n"), "\n") != 0 || !strings.HasSuffix(out, "\n") || len(out) < 2 {
		t.Errorf("want one confirmation line on stdout, got %q", out)
	}
}

// ---- ls ----

func TestPresetLs_BuiltinMark(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts()
	who, _ := whoJSON(t, o, "session")
	builtin := who.Result.Preset
	for _, machine := range []string{"", "codex", builtin} {
		t.Run("default="+machine, func(t *testing.T) {
			if machine != "" {
				presetOK(t, o, "use", machine)
			}
			list, _ := lsJSON(t, o)
			marked := 0
			for _, row := range list {
				if row.Builtin == nil {
					t.Errorf("%s is missing a boolean builtin field", row.Name)
				} else if *row.Builtin {
					marked++
					if row.Name != builtin {
						t.Errorf("builtin row = %q, want %q from who session", row.Name, builtin)
					}
				}
				if row.Default != (row.Name == machine) {
					t.Errorf("%s: default = %t with machine default %q", row.Name, row.Default, machine)
				}
			}
			if marked != 1 {
				t.Errorf("%d rows are marked builtin, want exactly one", marked)
			}
		})
	}
}

func TestPresetLs_BuiltinHelp(t *testing.T) {
	r := run(t, "preset", "ls", "-h")
	if r.exit != 0 || !strings.Contains(r.stdout, "builtin") {
		t.Errorf("preset ls help must document builtin: %+v", r)
	}
}

func TestPresetLs_JSONMarksDefaultAndSources(t *testing.T) {
	home := t.TempDir()
	writeConfig(t, home, "preset: codex\n")
	mine := writePreset(t, home, "mine", "description: mine\nextends: claude\n")

	list, env := lsJSON(t, opts{home: home})
	var names []string
	for _, e := range list {
		names = append(names, e.Name)
	}
	if want := []string{"antigravity", "claude", "claude-codex-kimi", "codex", "mine", "opencode-muse", "pi-gemini"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %v, want %v (sorted)", names, want)
	}
	for _, e := range list {
		wantSource := "shipped"
		if e.Name == "mine" {
			wantSource = "user"
		}
		if e.Source != wantSource {
			t.Errorf("%s: source = %q, want %q", e.Name, e.Source, wantSource)
		}
		if e.Default != (e.Name == "codex") {
			t.Errorf("%s: default = %v", e.Name, e.Default)
		}
		if (e.Path != "") != (e.Name == "mine") {
			t.Errorf("%s: path = %q (only user and repo presets carry one)", e.Name, e.Path)
		}
		if e.Description == "" {
			t.Errorf("%s: description is empty", e.Name)
		}
	}
	if got := findPreset(list, "mine"); got.Path != mine || got.Extends != "claude" || got.Description != "mine" {
		t.Errorf("mine = %+v", got)
	}
	if got := findPreset(list, "claude-codex-kimi"); got.Extends != "claude" {
		t.Errorf("claude-codex-kimi.extends = %q", got.Extends)
	}
	if len(env.Warnings) != 0 {
		t.Errorf("warnings = %v", env.Warnings)
	}
}

func TestPresetLs_RepoPresetsAndShadowing(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"),
		"presets:\n  team:\n    description: repo team\n  solo:\n    description: repo solo\n")
	userTeam := writePreset(t, home, "team", "description: user team\n")

	list, _ := lsJSON(t, opts{home: home, dir: repo})
	team, solo := findPreset(list, "team"), findPreset(list, "solo")
	if team == nil || team.Source != "user" || team.Path != userTeam || team.Description != "user team" {
		t.Errorf("team = %+v, want the user definition only (a shadowed one is not listed)", team)
	}
	if solo == nil || solo.Source != "repo" || solo.Path != gigYAML {
		t.Errorf("solo = %+v, want source repo with the gig.yaml path", solo)
	}
	n := 0
	for _, e := range list {
		if e.Name == "team" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("team listed %d times", n)
	}
	// Outside the repo only user and shipped presets are visible.
	list, _ = lsJSON(t, opts{home: home})
	if findPreset(list, "solo") != nil {
		t.Error("a repo preset must not be listed outside its repo")
	}
}

func TestPresetLs_InvalidFileWarnsAndIsOmitted(t *testing.T) {
	home := t.TempDir()
	bad := writePreset(t, home, "bad", "colour: red\n")
	list, env := lsJSON(t, opts{home: home})
	if findPreset(list, "bad") != nil || len(list) != 6 {
		t.Errorf("list = %+v, want only the six shipped presets", list)
	}
	if !anyWarning(env.Warnings, bad) {
		t.Errorf("warnings = %v, want one naming %s", env.Warnings, bad)
	}
	r := runEnv(t, opts{home: home}, "preset", "ls")
	if r.exit != 0 || !strings.Contains(r.stderr, "warning: ") || !strings.Contains(r.stderr, bad) {
		t.Errorf("exit %d, stderr %q", r.exit, r.stderr)
	}
}

func TestPresetLs_HumanColumns(t *testing.T) {
	m := newModelsEnv(t)
	writeConfig(t, m.home, "preset: codex\n")
	r := runEnv(t, m.opts(), "preset", "ls")
	const want = `NAME                SOURCE    DEFAULT   DESCRIPTION
antigravity         shipped             Antigravity (agy) with Gemini models
claude              shipped             Claude Code for session and worker; the built-in default
claude-codex-kimi   shipped             Session and orchestrator on Claude Code; worker and review on Codex; fast on Kimi
codex               shipped   *         OpenAI Codex for session and worker
opencode-muse       shipped             OpenCode with Meta Muse models
pi-gemini           shipped             pi coding agent with Gemini models
`
	if r.exit != 0 || r.stderr != "" || r.stdout != want {
		t.Errorf("exit %d, stderr %q\nstdout:\n%s\nwant:\n%s", r.exit, r.stderr, r.stdout, want)
	}
}

func TestPresetLs_ArgumentsAreUsageErrors(t *testing.T) {
	fail(t, opts{}, 2, "preset", "ls", "extra")
	fail(t, opts{}, 2, "preset", "ls", "--bogus")
}

// ---- show ----

func TestPresetShow_JSON(t *testing.T) {
	e := showJSON(t, opts{}, "claude-codex-kimi")
	want := presetEntry{
		Name: "claude-codex-kimi", Source: "shipped", Default: false, Extends: "claude",
		Description: "Session and orchestrator on Claude Code; worker and review on Codex; fast on Kimi",
		Roles:       map[string]map[string]string{"worker": {"cli": "codex"}, "fast": {"cli": "kimi"}},
	}
	if !reflect.DeepEqual(e, want) {
		t.Errorf("show claude-codex-kimi = %+v", e)
	}
	if e := showJSON(t, opts{}, "antigravity"); e.Description != "Antigravity (agy) with Gemini models" {
		t.Errorf("show antigravity description = %q", e.Description)
	}
	if e := showJSON(t, opts{}, "pi-gemini"); e.Description != "pi coding agent with Gemini models" {
		t.Errorf("show pi-gemini description = %q", e.Description)
	}
	if e := showJSON(t, opts{}, "opencode-muse"); e.Description != "OpenCode with Meta Muse models" {
		t.Errorf("show opencode-muse description = %q", e.Description)
	}

	// The preset as defined, not flattened; the default flag and path for a user preset.
	home := t.TempDir()
	writeConfig(t, home, "preset: mine\n")
	path := writePreset(t, home, "mine", "description: d\nextends: claude\nroles:\n  review: { cli: codex, effort: high }\n")
	e = showJSON(t, opts{home: home}, "mine")
	want = presetEntry{
		Name: "mine", Source: "user", Path: path, Default: true, Description: "d", Extends: "claude",
		Roles: map[string]map[string]string{"review": {"cli": "codex", "effort": "high"}},
	}
	if !reflect.DeepEqual(e, want) {
		t.Errorf("show mine = %+v\nwant        %+v", e, want)
	}
}

func TestPresetShow_RepoPreset(t *testing.T) {
	repo := gitRepo(t)
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"), "presets:\n  team:\n    roles:\n      worker: { cli: codex }\n")
	e := showJSON(t, opts{dir: repo}, "team")
	if e.Source != "repo" || e.Path != gigYAML || e.Roles["worker"]["cli"] != "codex" {
		t.Errorf("show team = %+v", e)
	}
}

func TestPresetShow_Human(t *testing.T) {
	r := runEnv(t, opts{}, "preset", "show", "claude-codex-kimi")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	first, body, _ := strings.Cut(r.stdout, "\n")
	if first != "# claude-codex-kimi (shipped)" {
		t.Errorf("first line = %q", first)
	}
	var doc struct {
		Extends string                       `yaml:"extends"`
		Roles   map[string]map[string]string `yaml:"roles"`
	}
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil || doc.Extends != "claude" || doc.Roles["worker"]["cli"] != "codex" || doc.Roles["fast"]["cli"] != "kimi" {
		t.Errorf("body is not the preset as YAML (%v): %q", err, body)
	}

	home := t.TempDir()
	path := writePreset(t, home, "mine", "description: d\n")
	r = runEnv(t, opts{home: home}, "preset", "show", "mine")
	if first, _, _ := strings.Cut(r.stdout, "\n"); first != "# mine (user: "+path+")" {
		t.Errorf("first line = %q", first)
	}
}

func TestPresetShow_Errors(t *testing.T) {
	r := fail(t, opts{}, 1, "preset", "show", "nope")
	if !strings.Contains(r.stderr, "nope") {
		t.Errorf("stderr = %q", r.stderr)
	}
	r = runEnv(t, opts{}, "preset", "show", "nope", "--json")
	if code, _ := errorEnvelope(t, r); r.exit != 1 || code != "operational" {
		t.Errorf("exit %d, code %q", r.exit, code)
	}
	fail(t, opts{}, 2, "preset", "show")
	fail(t, opts{}, 2, "preset", "show", "a", "b")
}

// ---- use ----

func TestPresetUse_WritesConfigAndWhoReadsIt(t *testing.T) {
	home := t.TempDir()
	r := runEnv(t, opts{home: home}, "preset", "use", "codex")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	oneLine(t, r.stdout)
	if got := readFile(t, configPath(home)); got != "preset: codex\n" {
		t.Errorf("config.yaml = %q", got)
	}
	if left := dirFiles(t, filepath.Dir(configPath(home))); !reflect.DeepEqual(left, []string{"config.yaml"}) {
		t.Errorf("config root holds %v; temp files must not be left behind", left)
	}
	env, _ := whoJSON(t, opts{home: home}, "worker")
	if env.Result.Preset != "codex" || src(t, env, 2).Layer != "config" || src(t, env, 2).Set["preset"] != "codex" {
		t.Errorf("who after use: %+v / %+v", env.Result, env.Sources)
	}

	// A user preset is a valid machine default, and it replaces the previous one.
	writePreset(t, home, "mine", "roles:\n  worker: { cli: agy }\n")
	if r := runEnv(t, opts{home: home}, "preset", "use", "mine"); r.exit != 0 {
		t.Fatalf("use mine: exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readFile(t, configPath(home)); got != "preset: mine\n" {
		t.Errorf("config.yaml = %q", got)
	}
}

func TestPresetUse_JSON(t *testing.T) {
	home := t.TempDir()
	env, _ := presetOK(t, opts{home: home}, "use", "codex")
	if got := string(env.Result); !strings.Contains(got, `"preset": "codex"`) {
		t.Errorf("result = %s", got)
	}
	env, _ = presetOK(t, opts{home: home}, "use", "--clear")
	if got := string(env.Result); !strings.Contains(got, `"preset": ""`) {
		t.Errorf("result = %s", got)
	}
}

func TestPresetUse_RefusesBadTargets(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"), "presets:\n  team:\n    roles:\n      worker: { cli: codex }\n")

	r := fail(t, opts{home: home, dir: repo}, 1, "preset", "use", "team")
	for _, want := range []string{`preset "team" is defined only in ` + gigYAML, "the machine default must be a user or shipped preset"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr = %q, want %q", r.stderr, want)
		}
	}
	fail(t, opts{home: home}, 1, "preset", "use", "nope")
	fail(t, opts{home: home}, 2, "preset", "use", "bad/name")
	if exists(configPath(home)) {
		t.Error("a refused use must not create config.yaml")
	}

	// An unusable user preset (cycle) is not a valid default either.
	writePreset(t, home, "a", "extends: b\n")
	writePreset(t, home, "b", "extends: a\n")
	fail(t, opts{home: home}, 1, "preset", "use", "a")

	// A refusal keeps the existing default.
	writeConfig(t, home, "preset: codex\n")
	fail(t, opts{home: home}, 1, "preset", "use", "nope")
	if got := readFile(t, configPath(home)); got != "preset: codex\n" {
		t.Errorf("config.yaml = %q after a refused use", got)
	}
}

func TestPresetUse_ClearRemovesConfig(t *testing.T) {
	home := t.TempDir()
	writeConfig(t, home, "preset: codex\n")
	r := runEnv(t, opts{home: home}, "preset", "use", "--clear")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	oneLine(t, r.stdout)
	if exists(configPath(home)) {
		t.Error("config.yaml must be removed")
	}
	// Success when it is already absent.
	if r := runEnv(t, opts{home: home}, "preset", "use", "--clear"); r.exit != 0 {
		t.Errorf("clear when absent: exit %d, stderr %q", r.exit, r.stderr)
	}
	if env, _ := whoJSON(t, opts{home: home}, "worker"); env.Result.Preset != "claude" {
		t.Errorf("preset = %q after clear", env.Result.Preset)
	}
}

func TestPresetUse_ArgumentCombinationsAreUsageErrors(t *testing.T) {
	home := t.TempDir()
	writeConfig(t, home, "preset: claude-codex-kimi\n")
	fail(t, opts{home: home}, 2, "preset", "use")
	fail(t, opts{home: home}, 2, "preset", "use", "codex", "--clear")
	fail(t, opts{home: home}, 2, "preset", "use", "a", "b")
	if got := readFile(t, configPath(home)); got != "preset: claude-codex-kimi\n" {
		t.Errorf("config.yaml = %q; usage errors change nothing", got)
	}
}

// ---- put ----

const mineBody = "description: keep me\nroles:\n  worker:\n    cli: codex\n"

func TestPresetPut_CreatesAndReplaces(t *testing.T) {
	home := t.TempDir()
	path := presetPath(home, "mine")

	r := runEnv(t, opts{home: home, stdin: `{"extends":"claude","roles":{"worker":{"cli":"codex"}}}`}, "preset", "put", "mine")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if want := `saved preset "mine" (` + path + ")\n"; r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
	if got := readYAML(t, path); !reflect.DeepEqual(got, map[string]any{
		"extends": "claude", "roles": map[string]any{"worker": map[string]any{"cli": "codex"}}}) {
		t.Errorf("mine.yaml = %v", got)
	}

	// The whole preset is replaced: no extends survives.
	r = runEnv(t, opts{home: home, stdin: `{"roles":{"worker":{"cli":"agy"}}}`}, "preset", "put", "mine")
	if r.exit != 0 {
		t.Fatalf("replace: exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readYAML(t, path); !reflect.DeepEqual(got, map[string]any{
		"roles": map[string]any{"worker": map[string]any{"cli": "agy"}}}) {
		t.Errorf("replaced mine.yaml = %v", got)
	}
	if got := dirFiles(t, filepath.Dir(path)); !reflect.DeepEqual(got, []string{"mine.yaml"}) {
		t.Errorf("presets/ holds %v; temp files must not be left behind", got)
	}
}

func TestPresetPut_StableKeyOrder(t *testing.T) {
	home := t.TempDir()
	stdin := `{"roles":{"fast":{"effort":"low","model":"mq","cli":"codex"},"zeta":{"cli":"codex"},"session":{"cli":"claude"},` +
		`"review":{"cli":"codex"},"worker":{"effort":"high","cli":"codex","model":"m"}},` +
		`"extends":"claude","description":"d"}`
	r := runEnv(t, opts{home: home, stdin: stdin}, "preset", "put", "ordered")
	if r.exit == 0 {
		t.Fatalf("`zeta` is not a shipped role, put must refuse: %q", r.stdout)
	}
	stdin = strings.Replace(stdin, `"zeta":{"cli":"codex"},`, "", 1)
	if r := runEnv(t, opts{home: home, stdin: stdin}, "preset", "put", "ordered"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	want := `description: d
extends: claude
roles:
  session:
    cli: claude
  worker:
    cli: codex
    model: m
    effort: high
  review:
    cli: codex
  fast:
    cli: codex
    model: mq
    effort: low
`
	if got := readFile(t, presetPath(home, "ordered")); got != want {
		t.Errorf("ordered.yaml =\n%s\nwant\n%s", got, want)
	}
}

func TestPresetPut_JSONResultIsTheStoredPreset(t *testing.T) {
	home := t.TempDir()
	env, _ := presetOK(t, opts{home: home, stdin: `{"description":"d","extends":"claude","roles":{"review":{"cli":"codex"}}}`}, "put", "mine")
	var e presetEntry
	if err := json.Unmarshal(env.Result, &e); err != nil {
		t.Fatal(err)
	}
	want := presetEntry{Name: "mine", Source: "user", Path: presetPath(home, "mine"), Description: "d",
		Extends: "claude", Roles: map[string]map[string]string{"review": {"cli": "codex"}}}
	if !reflect.DeepEqual(e, want) {
		t.Errorf("result = %+v\nwant     %+v", e, want)
	}
}

func TestPreset_OrchestratorWrites(t *testing.T) {
	o := opts{home: t.TempDir(), stdin: `{"extends":"codex","roles":{"orchestrator":{"effort":"low"}}}`}
	presetOK(t, o, "put", "mine")
	o.stdin = ""
	presetOK(t, o, "set", "mine", "orchestrator.model", "custom")
	env, r := whoJSON(t, o, "orchestrator", "--preset", "mine")
	if got, want := picked(env), (pick{"codex", "custom", "low"}); got != want || r.stderr != "" {
		t.Errorf("lookup after preset writes = %+v, stderr %q, want %+v", got, r.stderr, want)
	}
}

func TestPresetPut_EmptyObjectIsAnEmptyPreset(t *testing.T) {
	home := t.TempDir()
	if r := runEnv(t, opts{home: home, stdin: `{}`}, "preset", "put", "empty"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readYAML(t, presetPath(home, "empty")); len(got) != 0 {
		t.Errorf("empty.yaml = %v", got)
	}
}

// Every refused put leaves the existing file byte-identical.
func TestPresetPut_RefusalsChangeNothing(t *testing.T) {
	repo := gitRepo(t)
	writeFile(t, filepath.Join(repo, "gig.yaml"), "presets:\n  repoonly:\n    roles:\n      worker: { cli: codex }\n")

	long := strings.Repeat("x", 129)
	cases := []struct {
		name  string
		stdin string
		exit  int
	}{
		// malformed input: usage (2)
		{"empty stdin", ``, 2},
		{"whitespace stdin", " \n", 2},
		{"malformed JSON", `{"roles":`, 2},
		{"not an object", `[]`, 2},
		{"unknown key", `{"colour":"red"}`, 2},
		{"unknown role pick key", `{"roles":{"worker":{"cli":"codex","speed":"fast"}}}`, 2},
		{"wrong field type", `{"description":5}`, 2},
		{"model too long", `{"roles":{"worker":{"cli":"codex","model":"` + long + `"}}}`, 2},
		{"model multi-line", `{"roles":{"worker":{"cli":"codex","model":"a\nb"}}}`, 2},
		{"invalid role name", `{"roles":{"bad role":{"cli":"codex"}}}`, 2},
		{"invalid extends name", `{"extends":"bad/name"}`, 2},
		// well-formed but forbidden or missing: operational (1)
		{"unknown CLI", `{"roles":{"worker":{"cli":"nope"}}}`, 1},
		{"unknown role", `{"roles":{"nonesuch":{"cli":"codex"}}}`, 1},
		{"effort not offered", `{"roles":{"worker":{"cli":"codex","effort":"ultra"}}}`, 1},
		{"effort not offered by inherited CLI", `{"extends":"codex","roles":{"worker":{"effort":"max"}}}`, 1},
		{"effort checked against the worker's CLI", `{"roles":{"worker":{"cli":"codex"},"review":{"effort":"max"}}}`, 1},
		{"missing parent", `{"extends":"ghost"}`, 1},
		{"self cycle", `{"extends":"mine"}`, 1},
		{"repo-only parent", `{"extends":"repoonly"}`, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			path := writePreset(t, home, "mine", mineBody)
			o := opts{home: home, dir: repo, stdin: c.stdin}
			r := runEnv(t, o, "preset", "put", "mine")
			if r.exit != c.exit || r.stdout != "" || r.stderr == "" {
				t.Fatalf("exit %d, stdout %q, stderr %q; want exit %d with stderr only", r.exit, r.stdout, r.stderr, c.exit)
			}
			if got := readFile(t, path); got != mineBody {
				t.Errorf("mine.yaml changed to %q", got)
			}
			if files := dirFiles(t, filepath.Dir(path)); !reflect.DeepEqual(files, []string{"mine.yaml"}) {
				t.Errorf("presets/ holds %v", files)
			}
			// With --json the refusal is an error envelope of the same code.
			jr := runEnv(t, o, "preset", "put", "mine", "--json")
			code, _ := errorEnvelope(t, jr)
			wantCode := map[int]string{1: "operational", 2: "usage"}[c.exit]
			if jr.exit != c.exit || code != wantCode {
				t.Errorf("--json: exit %d, code %q; want %d, %q", jr.exit, code, c.exit, wantCode)
			}
		})
	}
}

func TestPresetPut_NameRules(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home, stdin: `{}`}
	// A shipped name is forbidden (1); a malformed name is usage (2).
	fail(t, o, 1, "preset", "put", "claude")
	for _, name := range []string{"bad/name", "../evil", "bad name", "-x", strings.Repeat("a", 65)} {
		fail(t, o, 2, "preset", "put", name)
	}
	fail(t, o, 2, "preset", "put")
	if _, err := os.Stat(filepath.Join(home, ".config", "gig", "presets")); err == nil {
		files := dirFiles(t, filepath.Join(home, ".config", "gig", "presets"))
		t.Errorf("refused names must write nothing, presets/ holds %v", files)
	}
	if exists(filepath.Join(home, ".config", "gig", "evil.yaml")) || exists(filepath.Join(home, ".config", "evil.yaml")) {
		t.Error("a name must never escape the presets directory")
	}
}

func TestPresetPut_ValidEffortCases(t *testing.T) {
	home := t.TempDir()
	// Valid: claude offers max; kimi lists no efforts so any is accepted; the
	// session role with no cli of its own is on claude.
	for _, stdin := range []string{
		`{"roles":{"worker":{"cli":"claude","effort":"max"}}}`,
		`{"roles":{"worker":{"cli":"kimi","effort":"whatever"}}}`,
		`{"roles":{"session":{"effort":"max"}}}`,
		`{"extends":"claude-codex-kimi","roles":{"review":{"effort":"xhigh"}}}`,
	} {
		if r := runEnv(t, opts{home: home, stdin: stdin}, "preset", "put", "ok"); r.exit != 0 {
			t.Errorf("put %s: exit %d, stderr %q", stdin, r.exit, r.stderr)
		}
	}
}

const (
	codexDiscoverSpec = `{"reader":"codex"}`
	codexEffortHint   = "; gig models codex lists each model's efforts"
	codexRefusedUltra = `gig: roles.worker.effort: CLI "codex" does not offer effort "ultra" (offers: low, medium, high, xhigh)` + codexEffortHint
	codexRefusedLuna  = `gig: roles.worker.effort: CLI "codex" does not offer effort "ultra" (offers: low, medium, high, xhigh, max)` + codexEffortHint
	putSolUltra       = `{"roles":{"worker":{"cli":"codex","model":"gpt-6.2-sol","effort":"ultra"}}}`
	putWorkerUltra    = `{"roles":{"worker":{"cli":"codex","effort":"ultra"}}}`
	putSolHigh        = `{"roles":{"worker":{"cli":"codex","model":"gpt-6.2-sol","effort":"high"}}}`
)

func (m *modelsEnv) writeCodexEfforts(spec string, age time.Duration) {
	m.t.Helper()
	m.writeEntryFor("codex", spec, age,
		modelRow{ID: "gpt-6.2-sol", Efforts: []string{"low", "max", "ultra"}, Source: "tool"},
		modelRow{ID: "gpt-6-luna", Efforts: []string{"low", "medium", "high", "xhigh", "max", "max"}, Source: "tool"},
		modelRow{ID: "gpt-6.3-astra", Efforts: []string{"ultra"}, Source: "tool"},
		modelRow{ID: "gpt-5.6-sol", Efforts: []string{"ultra"}, Source: "tool"})
}

func (m *modelsEnv) checkPresetStateUnchanged() {
	m.t.Helper()
	homeState := filepath.Join(m.home, ".local", "state")
	before, homeBefore := snapshotFiles(m.t, m.state), snapshotFiles(m.t, homeState)
	m.t.Cleanup(func() {
		if !maps.Equal(before, snapshotFiles(m.t, m.state)) {
			m.t.Errorf("state under %s changed during preset write", m.state)
		}
		if !maps.Equal(homeBefore, snapshotFiles(m.t, homeState)) {
			m.t.Errorf("state under %s changed during preset write", homeState)
		}
		if n := m.runs("codex"); n != 0 {
			m.t.Errorf("codex ran %d times during preset write", n)
		}
	})
}

func TestPresetPut_CachedEfforts(t *testing.T) {
	for _, tc := range []struct {
		name, input, role, effort, refusal string
		setup                              func(*modelsEnv)
	}{
		{"pinned model", putSolUltra, "worker", "ultra", "", nil},
		{"different model", `{"roles":{"worker":{"cli":"codex","model":"gpt-6-luna","effort":"ultra"}}}`, "", "", codexRefusedLuna, nil},
		{"default model", putWorkerUltra, "worker", "ultra", "", nil},
		{"review follows worker CLI", `{"roles":{"worker":{"cli":"codex"},"review":{"effort":"ultra"}}}`, "review", "ultra", "", nil},
		{"inherited model", `{"extends":"base","roles":{"worker":{"effort":"ultra"}}}`, "", "", codexRefusedLuna, func(m *modelsEnv) {
			writePreset(m.t, m.home, "base", "roles:\n  worker: {cli: codex, model: gpt-6-luna}\n")
		}},
		{"stale entry", putSolUltra, "worker", "ultra", "", func(m *modelsEnv) {
			m.writeCodexEfforts(codexDiscoverSpec, 48*time.Hour)
		}},
		{"effort in definition", putSolHigh, "worker", "high", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newModelsEnv(t)
			m.writeCodexEfforts(codexDiscoverSpec, 0)
			if tc.setup != nil {
				tc.setup(m)
			}
			m.checkPresetStateUnchanged()
			o := m.opts()
			o.stdin = tc.input
			if tc.refusal != "" {
				assertPresetEffortRefused(t, o, tc.refusal)
				return
			}
			assertPresetEffortStored(t, o, tc.role, tc.effort, "put", "mine")
		})
	}
}

func TestPresetPut_DefaultEffortCache(t *testing.T) {
	for _, tc := range []struct {
		name, cachedModel string
		wantRefusal       bool
	}{
		{"matching model", "gpt-6.2-sol", false},
		{"missing model", "gpt-6-luna", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newModelsEnv(t)
			defaultCache := *m
			defaultCache.state = filepath.Join(m.home, ".local", "state")
			defaultCache.writeEntryFor("codex", codexDiscoverSpec, 0,
				modelRow{ID: tc.cachedModel, Efforts: []string{"ultra"}, Source: "tool"})
			m.checkPresetStateUnchanged()

			o := opts{home: m.home, path: m.tools, stdin: putSolUltra}
			if tc.wantRefusal {
				assertPresetEffortRefused(t, o, codexRefusedUltra)
			} else {
				assertPresetEffortStored(t, o, "worker", "ultra", "put", "mine")
			}
		})
	}
}

func TestPresetPut_UnusableEffortCache(t *testing.T) {
	for _, tc := range []struct {
		name, input, refusal string
		setup                func(*modelsEnv)
	}{
		{"no entry", putWorkerUltra, codexRefusedUltra, nil},
		{"effort in definition", putSolHigh, "", nil},
		{"unlisted effort", `{"roles":{"worker":{"cli":"codex","effort":"bogus"}}}`,
			`gig: roles.worker.effort: CLI "codex" does not offer effort "bogus" (offers: low, medium, high, xhigh)` + codexEffortHint, nil},
		{"corrupt entry", putSolUltra, codexRefusedUltra, func(m *modelsEnv) {
			writeFile(m.t, m.cacheFile("codex"), "{not json")
		}},
		{"other spec", putSolUltra, codexRefusedUltra, func(m *modelsEnv) {
			m.writeCodexEfforts(`{"reader":"claude"}`, 0)
		}},
		{"other schema", putSolUltra, codexRefusedUltra, func(m *modelsEnv) {
			m.writeCodexEfforts(codexDiscoverSpec, 0)
			cache := m.cacheFile("codex")
			writeFile(m.t, cache, strings.Replace(readFile(m.t, cache), `"schema":1`, `"schema":2`, 1))
		}},
		{"unreadable entry", putSolUltra, codexRefusedUltra, func(m *modelsEnv) {
			mkdir(m.t, m.cacheFile("codex"))
		}},
		{"unusable state directory", putSolUltra, codexRefusedUltra, func(m *modelsEnv) {
			writeFile(m.t, filepath.Join(m.state, "gig"), "not a directory")
		}},
		{"no discovery", `{"roles":{"worker":{"cli":"custom","model":"gpt-6.2-sol","effort":"ultra"}}}`,
			`gig: roles.worker.effort: CLI "custom" does not offer effort "ultra" (offers: low)`, func(m *modelsEnv) {
				writeCLI(m.t, m.home, "custom", `description: CLI without discovery
start: [custom, --effort, "{effort}"]
can: {effort: [low]}
`)
				m.writeEntryFor("custom", codexDiscoverSpec, 0,
					modelRow{ID: "gpt-6.2-sol", Efforts: []string{"ultra"}, Source: "tool"})
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newModelsEnv(t)
			if tc.setup != nil {
				tc.setup(m)
			}
			m.checkPresetStateUnchanged()
			o := m.opts()
			o.stdin = tc.input
			if tc.refusal != "" {
				assertPresetEffortRefused(t, o, tc.refusal)
				return
			}
			assertPresetEffortStored(t, o, "worker", "high", "put", "mine")
		})
	}
}

func TestPresetEdits_AcceptCachedEffort(t *testing.T) {
	m := newModelsEnv(t)
	m.writeCodexEfforts(codexDiscoverSpec, 0)
	m.checkPresetStateUnchanged()
	writePreset(t, m.home, "mine", "description: pinned\nroles:\n  worker: {cli: codex, model: gpt-6.2-sol}\n")
	assertPresetEffortStored(t, m.opts(), "worker", "ultra", "set", "mine", "worker.effort", "ultra")
	assertPresetEffortStored(t, m.opts(), "worker", "ultra", "unset", "mine", "description")
	assertPresetEffortStored(t, m.opts(), "worker", "ultra", "cp", "mine", "copy")
	assertPresetEffortStored(t, m.opts(), "worker", "ultra", "mv", "copy", "moved")
}

func TestPresetMove_RepointsDependentWithCacheOnlyEffort(t *testing.T) {
	m := newModelsEnv(t)
	m.writeCodexEfforts(codexDiscoverSpec, 0)
	writePreset(t, m.home, "base", "roles:\n  worker: {cli: codex, model: gpt-6.2-sol}\n")
	o := m.opts()
	o.stdin = `{"extends":"base","roles":{"worker":{"effort":"ultra"}}}`
	assertPresetEffortStored(t, o, "worker", "ultra", "put", "kid")
	if err := os.Remove(m.cacheFile("codex")); err != nil {
		t.Fatal(err)
	}
	m.checkPresetStateUnchanged()

	o = m.opts()
	env, r := presetOK(t, o, "mv", "base", "trunk")
	if r.stderr != "" || len(env.Warnings) != 0 {
		t.Errorf("rename stderr = %q, warnings = %q", r.stderr, env.Warnings)
	}
	if exists(presetPath(m.home, "base")) || !exists(presetPath(m.home, "trunk")) {
		t.Error("rename did not move base to trunk")
	}
	kid := showJSON(t, o, "kid")
	if effort := kid.Roles["worker"]["effort"]; kid.Extends != "trunk" || effort != "ultra" {
		t.Errorf("kid extends %q with effort %q, want trunk and ultra", kid.Extends, effort)
	}
	kidPath := presetPath(m.home, "kid")
	before := readFile(t, kidPath)
	r = fail(t, o, 1, "preset", "set", "kid", "description", "x")
	if r.stderr != codexRefusedUltra+"\n" {
		t.Errorf("stderr = %q, want %q", r.stderr, codexRefusedUltra+"\n")
	}
	if got := readFile(t, kidPath); got != before {
		t.Errorf("refused edit changed kid to %q", got)
	}
}

func assertPresetEffortStored(t *testing.T, o opts, role, effort string, args ...string) {
	t.Helper()
	env, r := presetOK(t, o, args...)
	if r.stderr != "" || len(env.Warnings) != 0 {
		t.Errorf("preset %v: stderr = %q, warnings = %q", args, r.stderr, env.Warnings)
	}
	var entry presetEntry
	if err := json.Unmarshal(env.Result, &entry); err != nil {
		t.Fatal(err)
	}
	if got := entry.Roles[role]["effort"]; got != effort {
		t.Errorf("preset %v: %s effort = %q, want %q", args, role, got, effort)
	}
	if got := showJSON(t, o, entry.Name).Roles[role]["effort"]; got != effort {
		t.Errorf("preset %q: stored %s effort = %q, want %q", entry.Name, role, got, effort)
	}
}

func assertPresetEffortRefused(t *testing.T, o opts, want string) {
	t.Helper()
	r := fail(t, o, 1, "preset", "put", "mine")
	if r.stderr != want+"\n" {
		t.Errorf("stderr = %q, want %q", r.stderr, want+"\n")
	}
	if _, err := os.Stat(presetPath(o.home, "mine")); !os.IsNotExist(err) {
		t.Errorf("refused put left a preset: stat error = %v", err)
	}
}

func TestPresetPut_ChainLimitAndDependents(t *testing.T) {
	home := t.TempDir()
	// l5 -> l4 -> l3 -> l2 -> claude is five presets long.
	writePreset(t, home, "l2", "extends: claude\n")
	writePreset(t, home, "l3", "extends: l2\n")
	writePreset(t, home, "l4", "extends: l3\n")
	writePreset(t, home, "l5", "extends: l4\n")
	before := map[string]string{}
	for _, n := range []string{"l2", "l3", "l4", "l5"} {
		before[n] = readFile(t, presetPath(home, n))
	}
	unchanged := func() {
		t.Helper()
		for n, body := range before {
			if got := readFile(t, presetPath(home, n)); got != body {
				t.Errorf("%s.yaml changed to %q", n, got)
			}
		}
		if files := dirFiles(t, filepath.Dir(presetPath(home, "x"))); len(files) != len(before) {
			t.Errorf("presets/ holds %v", files)
		}
	}

	// A sixth link is refused.
	fail(t, opts{home: home, stdin: `{"extends":"l5"}`}, 1, "preset", "put", "l6")
	unchanged()

	// Lengthening a parent that existing presets extend is refused as well:
	// l2 -> claude-codex-kimi -> claude makes l5's chain six long.
	r := fail(t, opts{home: home, stdin: `{"extends":"claude-codex-kimi"}`}, 1, "preset", "put", "l2")
	if !strings.Contains(r.stderr, "l5") {
		t.Errorf("stderr = %q, want the dependent chain named", r.stderr)
	}
	unchanged()

	// A cycle through an existing preset is refused.
	fail(t, opts{home: home, stdin: `{"extends":"l5"}`}, 1, "preset", "put", "l2")
	unchanged()

	// Within the limit, the same edit works.
	if r := runEnv(t, opts{home: home, stdin: `{"extends":"claude"}`}, "preset", "put", "l2"); r.exit != 0 {
		t.Errorf("exit %d, stderr %q", r.exit, r.stderr)
	}
}

// ---- set / unset ----

func TestPresetSet_CreatesAndEditsOneField(t *testing.T) {
	home := t.TempDir()
	path := presetPath(home, "x")

	r := runEnv(t, opts{home: home}, "preset", "set", "x", "worker.cli", "codex")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	oneLine(t, r.stdout)
	if got := readFile(t, path); got != "roles:\n  worker:\n    cli: codex\n" {
		t.Errorf("x.yaml = %q", got)
	}
	for _, args := range [][]string{
		{"worker.model", "m1"}, {"worker.effort", "high"}, {"review.cli", "claude"},
		{"description", "hello world"}, {"extends", "claude"},
	} {
		if r := runEnv(t, opts{home: home}, append([]string{"preset", "set", "x"}, args...)...); r.exit != 0 {
			t.Fatalf("set %v: exit %d, stderr %q", args, r.exit, r.stderr)
		}
	}
	want := map[string]any{
		"description": "hello world", "extends": "claude",
		"roles": map[string]any{
			"worker": map[string]any{"cli": "codex", "model": "m1", "effort": "high"},
			"review": map[string]any{"cli": "claude"},
		},
	}
	if got := readYAML(t, path); !reflect.DeepEqual(got, want) {
		t.Errorf("x.yaml = %v\nwant     %v", got, want)
	}
	// Setting one field again replaces just that field.
	if r := runEnv(t, opts{home: home}, "preset", "set", "x", "worker.model", "m2"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readYAML(t, path)["roles"].(map[string]any)["worker"]; !reflect.DeepEqual(got, map[string]any{"cli": "codex", "model": "m2", "effort": "high"}) {
		t.Errorf("worker = %v", got)
	}
}

func TestPresetSet_JSONResultIsTheStoredPreset(t *testing.T) {
	home := t.TempDir()
	env, _ := presetOK(t, opts{home: home}, "set", "x", "worker.cli", "codex")
	var e presetEntry
	if err := json.Unmarshal(env.Result, &e); err != nil {
		t.Fatal(err)
	}
	if e.Name != "x" || e.Source != "user" || e.Path != presetPath(home, "x") || e.Roles["worker"]["cli"] != "codex" {
		t.Errorf("result = %+v", e)
	}
}

func TestPresetSet_RefusalsChangeNothing(t *testing.T) {
	long := strings.Repeat("x", 129)
	cases := []struct {
		name string
		args []string
		exit int
	}{
		{"bad path", []string{"bogus", "v"}, 2},
		{"role without a field", []string{"worker", "v"}, 2},
		{"unknown field", []string{"worker.speed", "fast"}, 2},
		{"empty role", []string{".cli", "codex"}, 2},
		{"too deep", []string{"worker.cli.x", "codex"}, 2},
		{"malformed role name", []string{"bad/role.cli", "codex"}, 2},
		{"model too long", []string{"worker.model", long}, 2},
		{"model multi-line", []string{"worker.model", "a\nb"}, 2},
		{"unknown role", []string{"nonesuch.cli", "codex"}, 1},
		{"unknown CLI", []string{"worker.cli", "nope"}, 1},
		{"effort not offered", []string{"worker.effort", "ultra"}, 1},
		{"missing parent", []string{"extends", "ghost"}, 1},
		{"self cycle", []string{"extends", "mine"}, 1},
		{"malformed parent name", []string{"extends", "bad/name"}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			path := writePreset(t, home, "mine", mineBody) // worker is on codex
			fail(t, opts{home: home}, c.exit, append([]string{"preset", "set", "mine"}, c.args...)...)
			if got := readFile(t, path); got != mineBody {
				t.Errorf("mine.yaml changed to %q", got)
			}
			if files := dirFiles(t, filepath.Dir(path)); !reflect.DeepEqual(files, []string{"mine.yaml"}) {
				t.Errorf("presets/ holds %v", files)
			}
		})
	}
	fail(t, opts{}, 2, "preset", "set", "x", "worker.cli")
	fail(t, opts{}, 2, "preset", "set", "x")
	fail(t, opts{}, 2, "preset", "set", "x", "worker.cli", "codex", "extra")
}

func TestPresetSet_ShippedNameIsRefusedWithHint(t *testing.T) {
	home := t.TempDir()
	r := fail(t, opts{home: home}, 1, "preset", "set", "claude", "worker.cli", "codex")
	if !strings.Contains(r.stderr, "gig preset cp") {
		t.Errorf("stderr = %q, want a hint to gig preset cp", r.stderr)
	}
	fail(t, opts{home: home}, 1, "preset", "unset", "codex", "worker.cli")
	if exists(presetPath(home, "claude")) || exists(presetPath(home, "codex")) {
		t.Error("a shipped name must not be written")
	}
	r = runEnv(t, opts{home: home}, "preset", "set", "claude", "worker.cli", "codex", "--json")
	if code, _ := errorEnvelope(t, r); r.exit != 1 || code != "operational" {
		t.Errorf("--json: exit %d, code %q", r.exit, code)
	}
}

func TestPresetSet_LeavesTheRepoPresetAlone(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	repoBody := "presets:\n  team:\n    roles:\n      worker: { cli: codex }\n"
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"), repoBody)
	if r := runEnv(t, opts{home: home, dir: repo}, "preset", "set", "team", "review.cli", "claude"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readFile(t, gigYAML); got != repoBody {
		t.Errorf("gig.yaml was modified: %q", got)
	}
	// A new user preset now shadows the repo one: it has only what was set.
	e := showJSON(t, opts{home: home, dir: repo}, "team")
	if e.Source != "user" || !reflect.DeepEqual(e.Roles, map[string]map[string]string{"review": {"cli": "claude"}}) {
		t.Errorf("team = %+v", e)
	}
}

func TestPresetUnset_RemovesFieldsAndEmptyRoles(t *testing.T) {
	home := t.TempDir()
	path := writePreset(t, home, "x", `description: d
extends: claude
roles:
  worker: { cli: codex, model: m }
  review: { effort: low }
`)
	unset := func(field string) {
		t.Helper()
		r := runEnv(t, opts{home: home}, "preset", "unset", "x", field)
		if r.exit != 0 || r.stderr != "" {
			t.Fatalf("unset %s: exit %d, stderr %q", field, r.exit, r.stderr)
		}
		oneLine(t, r.stdout)
	}
	unset("worker.model")
	if got := readYAML(t, path)["roles"].(map[string]any)["worker"]; !reflect.DeepEqual(got, map[string]any{"cli": "codex"}) {
		t.Errorf("worker = %v", got)
	}
	unset("review.effort") // the role is left with no fields, so it is removed
	if roles := readYAML(t, path)["roles"].(map[string]any); !reflect.DeepEqual(roles, map[string]any{"worker": map[string]any{"cli": "codex"}}) {
		t.Errorf("roles = %v, want review removed", roles)
	}
	unset("description")
	unset("extends")
	if got := readYAML(t, path); !reflect.DeepEqual(got, map[string]any{"roles": map[string]any{"worker": map[string]any{"cli": "codex"}}}) {
		t.Errorf("x.yaml = %v", got)
	}
	unset("worker.cli")
	if got := readYAML(t, path); len(got) != 0 {
		t.Errorf("x.yaml = %v, want an empty preset once every field is gone", got)
	}
}

func TestPresetUnset_CreatesPresetWhenMissing(t *testing.T) {
	home := t.TempDir()
	r := runEnv(t, opts{home: home}, "preset", "unset", "fresh", "worker.model")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if !exists(presetPath(home, "fresh")) {
		t.Error("unset must create the preset when it is missing")
	}
	if got := readYAML(t, presetPath(home, "fresh")); len(got) != 0 {
		t.Errorf("fresh.yaml = %v", got)
	}
}

func TestPresetUnset_Errors(t *testing.T) {
	home := t.TempDir()
	path := writePreset(t, home, "mine", mineBody)
	fail(t, opts{home: home}, 2, "preset", "unset", "mine", "bogus")
	fail(t, opts{home: home}, 2, "preset", "unset", "mine", "worker")
	fail(t, opts{home: home}, 2, "preset", "unset", "mine", "worker.speed")
	fail(t, opts{home: home}, 2, "preset", "unset", "mine")
	fail(t, opts{home: home}, 2, "preset", "unset", "mine", "worker.cli", "extra")
	fail(t, opts{home: home}, 1, "preset", "unset", "claude", "worker.cli")
	if got := readFile(t, path); got != mineBody {
		t.Errorf("mine.yaml changed to %q", got)
	}
	// Removing a field can break validation (kimi lists no efforts, claude
	// does not offer "turbo"): such an unset is refused and changes nothing.
	body := "roles:\n  worker: { cli: kimi, effort: turbo }\n"
	p2 := writePreset(t, home, "eff", body)
	fail(t, opts{home: home}, 1, "preset", "unset", "eff", "worker.cli")
	if got := readFile(t, p2); got != body {
		t.Errorf("eff.yaml changed to %q", got)
	}
}

// ---- cp ----

func TestPresetCp_CopiesTheRawDefinition(t *testing.T) {
	home := t.TempDir()
	r := runEnv(t, opts{home: home}, "preset", "cp", "claude-codex-kimi", "mine")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	oneLine(t, r.stdout)
	got := readYAML(t, presetPath(home, "mine"))
	if got["extends"] != "claude" || !reflect.DeepEqual(got["roles"], map[string]any{"worker": map[string]any{"cli": "codex"}, "fast": map[string]any{"cli": "kimi"}}) {
		t.Errorf("mine.yaml = %v, want extends claude, worker on codex and fast on kimi (raw, not flattened)", got)
	}
	if got["description"] != "Copy of claude-codex-kimi" {
		t.Errorf("mine.yaml description = %v, want Copy of claude-codex-kimi", got["description"])
	}
	// A copied shipped preset is editable.
	if r := runEnv(t, opts{home: home}, "preset", "set", "mine", "review.cli", "claude"); r.exit != 0 {
		t.Errorf("set on the copy: exit %d, stderr %q", r.exit, r.stderr)
	}
}

func TestPresetCp_CopiesUserAndRepoPresets(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	writeFile(t, filepath.Join(repo, "gig.yaml"), `presets:
  team:
    description: repo team
    roles:
      review: { cli: codex }
  child:
    extends: team
`)
	writePreset(t, home, "base", "roles:\n  worker: { cli: agy }\n")
	if r := runEnv(t, opts{home: home}, "preset", "cp", "base", "baby"); r.exit != 0 {
		t.Fatalf("user copy: exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readYAML(t, presetPath(home, "baby")); got["description"] != "Copy of base" ||
		!reflect.DeepEqual(got["roles"], map[string]any{"worker": map[string]any{"cli": "agy"}}) {
		t.Errorf("baby.yaml = %v", got)
	}
	if r := runEnv(t, opts{home: home, dir: repo}, "preset", "cp", "team", "mine"); r.exit != 0 {
		t.Fatalf("repo copy: exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readYAML(t, presetPath(home, "mine")); got["description"] != "Copy of team" {
		t.Errorf("mine.yaml = %v", got)
	}
	// A copied repo preset whose extends names a repo-only preset fails validation.
	fail(t, opts{home: home, dir: repo}, 1, "preset", "cp", "child", "kid")
	if exists(presetPath(home, "kid")) {
		t.Error("a refused copy must not write")
	}
}

func TestPresetCp_Refusals(t *testing.T) {
	home := t.TempDir()
	path := writePreset(t, home, "taken", mineBody)
	fail(t, opts{home: home}, 1, "preset", "cp", "claude", "taken")
	fail(t, opts{home: home}, 1, "preset", "cp", "claude", "codex") // shipped name
	fail(t, opts{home: home}, 1, "preset", "cp", "nope", "mine")    // unknown source
	fail(t, opts{home: home}, 2, "preset", "cp", "claude", "bad/name")
	fail(t, opts{home: home}, 2, "preset", "cp", "claude")
	fail(t, opts{home: home}, 2, "preset", "cp", "claude", "a", "b")
	if got := readFile(t, path); got != mineBody {
		t.Errorf("taken.yaml changed to %q", got)
	}
	if files := dirFiles(t, filepath.Dir(path)); !reflect.DeepEqual(files, []string{"taken.yaml"}) {
		t.Errorf("presets/ holds %v", files)
	}
}

func TestPresetCp_JSON(t *testing.T) {
	home := t.TempDir()
	env, _ := presetOK(t, opts{home: home}, "cp", "claude-codex-kimi", "mine")
	var e presetEntry
	if err := json.Unmarshal(env.Result, &e); err != nil {
		t.Fatal(err)
	}
	if e.Name != "mine" || e.Source != "user" || e.Extends != "claude" || e.Roles["worker"]["cli"] != "codex" || e.Roles["fast"]["cli"] != "kimi" {
		t.Errorf("result = %+v", e)
	}
}

func TestPresetCp_Description(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts()
	for _, tc := range []struct {
		to, want string
		flags    []string
	}{
		{"mine", "Copy of claude", nil},
		{"night", "Night shift", []string{"--description", "Night shift"}},
		{"literal", "--", []string{"--description", "--"}},
	} {
		t.Run(tc.to, func(t *testing.T) {
			env, _ := presetOK(t, o, append([]string{"cp", "claude", tc.to}, tc.flags...)...)
			doc := decodePresetDocument(t, env)
			want := map[string]any{
				"description": tc.want,
				"roles": map[string]any{
					"session": map[string]any{"cli": "claude"},
					"worker":  map[string]any{"cli": "claude"},
				},
			}
			if got := readYAML(t, presetPath(m.home, tc.to)); !reflect.DeepEqual(got, want) || doc.Description != tc.want {
				t.Errorf("stored copy = %v, result = %s, want %v", got, env.Result, want)
			}
		})
	}
}

func TestPresetCp_DescriptionRefusals(t *testing.T) {
	m := newModelsEnv(t)
	o := m.opts()
	writePreset(t, m.home, "taken", mineBody)
	root := filepath.Dir(configPath(m.home))
	before := snapshotFiles(t, root)
	for _, tc := range []struct {
		from, to, description, message string
		exit                           int
	}{
		{"claude", "mine", "", `the value of "description" must not be empty (use unset to remove it)`, 2},
		{"missing", "mine", "--json", `unknown preset "missing" (known: antigravity, claude, claude-codex-kimi, codex, opencode-muse, pi-gemini, taken)`, 1},
		{"claude", "taken", "New", `user preset "taken" already exists`, 1},
		{"claude", "codex", "New", `"codex" is a shipped preset name and cannot be used`, 1},
		{"claude", "antigravity", "New", `"antigravity" is a shipped preset name and cannot be used`, 1},
		{"claude", "claude-codex-kimi", "New", `"claude-codex-kimi" is a shipped preset name and cannot be used`, 1},
		{"claude", "opencode-muse", "New", `"opencode-muse" is a shipped preset name and cannot be used`, 1},
		{"claude", "pi-gemini", "New", `"pi-gemini" is a shipped preset name and cannot be used`, 1},
		{"claude", "bad/name", "New", `invalid preset name "bad/name" (letters, digits, _ and -; at most 64 characters, not starting with -)`, 2},
	} {
		t.Run(tc.message, func(t *testing.T) {
			r := fail(t, o, tc.exit, "preset", "cp", tc.from, tc.to, "--description", tc.description)
			if r.stderr != "gig: "+tc.message+"\n" {
				t.Errorf("stderr = %q, want %q", r.stderr, "gig: "+tc.message+"\n")
			}
		})
	}
	if !reflect.DeepEqual(before, snapshotFiles(t, root)) {
		t.Error("refused copies changed the config root")
	}
}

// ---- mv ----

func TestPresetMv_RepointsConfigAndExtends(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "base", mineBody)
	writePreset(t, home, "kid", "extends: base\nroles:\n  review: { cli: codex }\n")
	other := writePreset(t, home, "other", "extends: claude\n")
	otherBody := readFile(t, other)
	writeConfig(t, home, "preset: base\n")

	r := runEnv(t, opts{home: home}, "preset", "mv", "base", "core")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	oneLine(t, r.stdout)
	if exists(presetPath(home, "base")) {
		t.Error("base.yaml must be gone")
	}
	if got := readFile(t, presetPath(home, "core")); got != mineBody {
		t.Errorf("core.yaml = %q, want the moved content", got)
	}
	if got := readYAML(t, presetPath(home, "kid")); got["extends"] != "core" || got["roles"] == nil {
		t.Errorf("kid.yaml = %v, want extends core and the rest kept", got)
	}
	if got := readFile(t, configPath(home)); got != "preset: core\n" {
		t.Errorf("config.yaml = %q", got)
	}
	if got := readFile(t, other); got != otherBody {
		t.Errorf("other.yaml changed to %q", got)
	}
	// The renamed chain still resolves.
	if env, _ := whoJSON(t, opts{home: home}, "worker", "--preset", "kid"); env.Result.CLI != "codex" {
		t.Errorf("kid worker = %+v", env.Result)
	}
	if files := dirFiles(t, filepath.Dir(other)); !reflect.DeepEqual(files, []string{"core.yaml", "kid.yaml", "other.yaml"}) {
		t.Errorf("presets/ holds %v", files)
	}
}

func TestPresetMv_LeavesUnrelatedConfigAndRepoFilesAlone(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	repoBody := "preset: base\npresets:\n  kid:\n    extends: base\n"
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"), repoBody)
	writePreset(t, home, "base", mineBody)
	writeConfig(t, home, "preset: codex\n")
	if r := runEnv(t, opts{home: home, dir: repo}, "preset", "mv", "base", "core"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readFile(t, configPath(home)); got != "preset: codex\n" {
		t.Errorf("config.yaml = %q; it did not name the renamed preset", got)
	}
	if got := readFile(t, gigYAML); got != repoBody {
		t.Errorf("gig.yaml was modified: %q", got)
	}
}

func TestPresetMv_Refusals(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	writeFile(t, filepath.Join(repo, "gig.yaml"), "presets:\n  team:\n    roles:\n      worker: { cli: codex }\n")
	a := writePreset(t, home, "a", mineBody)
	b := writePreset(t, home, "b", "description: b\n")
	o := opts{home: home, dir: repo}

	fail(t, o, 1, "preset", "mv", "claude", "mine") // shipped source
	fail(t, o, 1, "preset", "mv", "team", "mine")   // repo source
	fail(t, o, 1, "preset", "mv", "nope", "mine")   // missing
	fail(t, o, 1, "preset", "mv", "a", "b")         // target exists
	fail(t, o, 1, "preset", "mv", "a", "codex")     // shipped target
	fail(t, o, 2, "preset", "mv", "a", "bad/name")
	fail(t, o, 2, "preset", "mv", "a")
	fail(t, o, 2, "preset", "mv", "a", "b", "c")
	if got := readFile(t, a); got != mineBody {
		t.Errorf("a.yaml changed to %q", got)
	}
	if got := readFile(t, b); got != "description: b\n" {
		t.Errorf("b.yaml changed to %q", got)
	}
	if files := dirFiles(t, filepath.Dir(a)); !reflect.DeepEqual(files, []string{"a.yaml", "b.yaml"}) {
		t.Errorf("presets/ holds %v", files)
	}
	r := runEnv(t, o, "preset", "mv", "claude", "mine", "--json")
	if code, _ := errorEnvelope(t, r); r.exit != 1 || code != "operational" {
		t.Errorf("--json: exit %d, code %q", r.exit, code)
	}
}

func TestPresetMv_JSON(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "base", mineBody)
	env, _ := presetOK(t, opts{home: home}, "mv", "base", "core")
	var e presetEntry
	if err := json.Unmarshal(env.Result, &e); err != nil {
		t.Fatal(err)
	}
	if e.Name != "core" || e.Source != "user" || e.Path != presetPath(home, "core") {
		t.Errorf("result = %+v", e)
	}
}

func TestPresetMv_JSONReflectsPostMoveNamespace(t *testing.T) {
	for _, shadowed := range []bool{false, true} {
		t.Run(fmt.Sprintf("shadowed=%t", shadowed), func(t *testing.T) {
			m := newModelsEnv(t)
			o := m.opts()
			o.dir = gitRepo(t)
			repoBody := "presets:\n  team: {extends: sample}\n"
			if shadowed {
				// The revealed repo sample is usable only if the user
				// child's parent was repointed to the new name.
				repoBody += "  sample: {extends: child}\n"
			}
			repoFile := writeFile(t, filepath.Join(o.dir, "gig.yaml"), repoBody)
			writePreset(t, m.home, "sample", "extends: claude\n")
			writePreset(t, m.home, "child", "extends: sample\n")
			writeConfig(t, m.home, "preset: sample\nignored: key\n")

			moved, moveResult := presetOK(t, o, "mv", "sample", "renamed")
			shown, showResult := presetOK(t, o, "show", "renamed")
			if string(moved.Result) != string(shown.Result) || !decodePresetDocument(t, moved).Default {
				t.Errorf("mv result = %s, want the default preset shown by show: %s", moved.Result, shown.Result)
			}
			wantWarnings := []string{}
			if !shadowed {
				wantWarnings = append(wantWarnings, fmt.Sprintf(`preset "team" in %s is unusable: extends unknown preset "sample"`, repoFile))
			}
			if !reflect.DeepEqual(shown.Warnings, wantWarnings) {
				t.Errorf("show warnings = %v, want %v", shown.Warnings, wantWarnings)
			}
			if !reflect.DeepEqual(moved.Warnings, shown.Warnings) || moveResult.stderr != showResult.stderr {
				t.Errorf("mv warnings = %v, stderr %q; want show warnings %v and stderr %q",
					moved.Warnings, moveResult.stderr, shown.Warnings, showResult.stderr)
			}
			if got := readYAML(t, presetPath(m.home, "child"))["extends"]; got != "renamed" {
				t.Errorf("child extends %v, want renamed", got)
			}
			if got := readFile(t, repoFile); got != repoBody {
				t.Errorf("gig.yaml was modified: %q", got)
			}
		})
	}
}

// ---- rm ----

func TestPresetRm_DeletesAUserPreset(t *testing.T) {
	home := t.TempDir()
	keep := writePreset(t, home, "keep", mineBody)
	writePreset(t, home, "gone", mineBody)
	r := runEnv(t, opts{home: home}, "preset", "rm", "gone")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	oneLine(t, r.stdout)
	if exists(presetPath(home, "gone")) || !exists(keep) {
		t.Error("rm must delete exactly the named preset")
	}
	writePreset(t, home, "gone", mineBody)
	env, _ := presetOK(t, opts{home: home}, "rm", "gone")
	if got := string(env.Result); !strings.Contains(got, `"name": "gone"`) || !strings.Contains(got, `"removed": true`) {
		t.Errorf("result = %s", got)
	}
}

func TestPresetRm_Refusals(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	writeFile(t, filepath.Join(repo, "gig.yaml"), "presets:\n  team:\n    roles:\n      worker: { cli: codex }\n")
	writePreset(t, home, "core", mineBody)
	kid := writePreset(t, home, "kid", "extends: core\n")
	writeConfig(t, home, "preset: core\n")
	o := opts{home: home, dir: repo}

	fail(t, o, 1, "preset", "rm", "claude") // shipped
	fail(t, o, 1, "preset", "rm", "team")   // repo-defined
	fail(t, o, 1, "preset", "rm", "nope")   // missing
	r := fail(t, o, 1, "preset", "rm", "core")
	if !strings.Contains(r.stderr, "kid") {
		t.Errorf("stderr = %q, want the extending preset named", r.stderr)
	}
	fail(t, o, 2, "preset", "rm")
	fail(t, o, 2, "preset", "rm", "a", "b")
	fail(t, o, 2, "preset", "rm", "bad/name")

	if !exists(presetPath(home, "core")) || !exists(kid) {
		t.Error("a refused rm must delete nothing")
	}
	if got := readFile(t, configPath(home)); got != "preset: core\n" {
		t.Errorf("config.yaml = %q after a refused rm", got)
	}
	jr := runEnv(t, o, "preset", "rm", "claude", "--json")
	if code, _ := errorEnvelope(t, jr); jr.exit != 1 || code != "operational" {
		t.Errorf("--json: exit %d, code %q", jr.exit, code)
	}
}

func TestPresetRm_ClearsAMatchingDefaultWithWarning(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "solo", mineBody)
	writeConfig(t, home, "preset: solo\n")
	r := runEnv(t, opts{home: home}, "preset", "rm", "solo")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if !strings.Contains(r.stderr, `warning: machine default "solo" cleared`) {
		t.Errorf("stderr = %q", r.stderr)
	}
	if exists(configPath(home)) || exists(presetPath(home, "solo")) {
		t.Error("both the preset and the default naming it must be gone")
	}

	writePreset(t, home, "solo", mineBody)
	writeConfig(t, home, "preset: solo\n")
	env, _ := presetOK(t, opts{home: home}, "rm", "solo")
	if !anyWarning(env.Warnings, `machine default "solo" cleared`) {
		t.Errorf("warnings = %v", env.Warnings)
	}

	// A default naming a different preset stays.
	writePreset(t, home, "solo", mineBody)
	writeConfig(t, home, "preset: codex\n")
	if r := runEnv(t, opts{home: home}, "preset", "rm", "solo"); r.exit != 0 || r.stderr != "" {
		t.Errorf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readFile(t, configPath(home)); got != "preset: codex\n" {
		t.Errorf("config.yaml = %q", got)
	}
}

// ---- command shape, help and isolation ----

func TestPreset_BareCommandPrintsHelpAndUnknownSubcommandIsUsage(t *testing.T) {
	r := runEnv(t, opts{}, "preset")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	for _, sub := range []string{"ls", "show", "use", "put", "set", "unset", "cp", "mv", "rm"} {
		if !strings.Contains(r.stdout, "  "+sub+" ") {
			t.Errorf("gig preset help lacks %q:\n%s", sub, r.stdout)
		}
	}
	r = fail(t, opts{}, 2, "preset", "bogus")
	if !strings.Contains(r.stderr, `unknown command "bogus"`) {
		t.Errorf("stderr = %q", r.stderr)
	}
	r = runEnv(t, opts{}, "preset", "bogus", "--json")
	if code, _ := errorEnvelope(t, r); r.exit != 2 || code != "usage" {
		t.Errorf("exit %d, code %q", r.exit, code)
	}
}

func TestPreset_EverySubcommandHasToolkitHelp(t *testing.T) {
	for _, sub := range []string{"ls", "show", "use", "put", "set", "unset", "cp", "mv", "rm"} {
		r := runEnv(t, opts{}, "preset", sub, "--help")
		if r.exit != 0 {
			t.Errorf("preset %s --help: exit %d", sub, r.exit)
			continue
		}
		flags, examples := strings.Index(r.stdout, "\nFlags:"), strings.Index(r.stdout, "\nExamples:")
		if !strings.Contains(r.stdout, "Exit codes:") || flags < 0 || examples < flags {
			t.Errorf("preset %s --help must put Examples after Flags and list exit codes:\n%s", sub, r.stdout)
		}
		if !strings.Contains(r.stdout, "--json") {
			t.Errorf("preset %s --help lacks --json", sub)
		}
	}
}

// Presets live under $HOME/.config/gig only, and a different HOME sees nothing.
func TestPreset_WritesStayUnderTheTempHome(t *testing.T) {
	home := t.TempDir()
	if r := runEnv(t, opts{home: home, stdin: `{}`}, "preset", "put", "mine"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if r := runEnv(t, opts{home: home}, "preset", "use", "mine"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if list, _ := lsJSON(t, opts{}); findPreset(list, "mine") != nil {
		t.Error("a preset in another HOME must not be visible")
	}
	if env, _ := whoJSON(t, opts{}, "worker"); env.Result.Preset != "claude" {
		t.Errorf("another HOME's default leaked: %q", env.Result.Preset)
	}
	// With no $HOME the commands fail rather than guess a location.
	fail(t, opts{noHome: true, stdin: `{}`}, 1, "preset", "put", "mine")
	fail(t, opts{noHome: true}, 1, "preset", "ls")
}
