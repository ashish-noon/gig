package clis

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/sahil87/gig/internal/roles"
)

// raw is one definition file as written, before `extends` is flattened. Fields
// are optional here because a child may inherit them; validate checks what a
// single file can be checked for on its own.
type raw struct {
	Description string               `yaml:"description"`
	Extends     string               `yaml:"extends"`
	Start       []string             `yaml:"start"`
	Run         []string             `yaml:"run"`
	Prompt      string               `yaml:"prompt"`
	Roles       map[string]RoleEntry `yaml:"roles"`
	Can         rawCan               `yaml:"can"`
	Env         map[string]string    `yaml:"env"`
	SkillPrefix string               `yaml:"skill_prefix"`
	Discover    *Discover            `yaml:"discover"`
	Process     *rawProcess          `yaml:"process"`
	Skills      *Skills              `yaml:"skills"`
	Screen      *Screen              `yaml:"screen"`
	Chat        *rawChat             `yaml:"chat"`
	Events      *rawEvents           `yaml:"events"`
	StartPrompt string               `yaml:"start_prompt"`
	Verified    string               `yaml:"verified"`
}

// rawEvents keeps every events sub-key apart so `extends` can merge per key.
// Reply, note, path and the string payload fields are pointers so a child can
// set (or clear) a parent's value — an explicitly empty path wins, and is then
// a validation error rather than a silent inherit.
type rawEvents struct {
	Installer *EventInstaller        `yaml:"installer"`
	Path      *string                `yaml:"path"`
	Moments   map[string][]EventHook `yaml:"moments"`
	Payload   *rawEventPayload       `yaml:"payload"`
	Reply     *string                `yaml:"reply"`
	Note      *string                `yaml:"note"`
}

// rawEventPayload keeps every payload field apart so `extends` can merge per
// field.
type rawEventPayload struct {
	ChatField      *string  `yaml:"chat_field"`
	MidTurnSources []string `yaml:"mid_turn_sources"`
	IdleField      *string  `yaml:"idle_field"`
}

// rawChat keeps every chat sub-key apart so `extends` can merge per key.
type rawChat struct {
	ID         string          `yaml:"id"`
	Locate     *ChatLocate     `yaml:"locate"`
	Live       *ChatReader     `yaml:"live"`
	Export     *ChatReader     `yaml:"export"`
	Import     *ChatReader     `yaml:"import"`
	Resume     []string        `yaml:"resume"`
	Fork       []string        `yaml:"fork"`
	ForkCreate *ChatForkCreate `yaml:"fork_create"`
}

// chat converts the raw chat into the merged definition's Chat.
func (c *rawChat) chat() *Chat {
	if c == nil {
		return nil
	}
	return &Chat{
		ID: c.ID, Locate: c.Locate, Live: c.Live, Export: c.Export,
		Import: c.Import, Resume: c.Resume, Fork: c.Fork, ForkCreate: c.ForkCreate,
	}
}

// rawProcess keeps "host absent" apart from "host is an empty string", so a
// supplied host can be required to be non-empty.
type rawProcess struct {
	Binary  string   `yaml:"binary"`
	Comm    []string `yaml:"comm"`
	Host    *string  `yaml:"host"`
	Version []string `yaml:"version"`
}

// rawCan keeps "unset" apart from "false" so `can` merges per field.
type rawCan struct {
	Run    *bool    `yaml:"run"`
	Effort []string `yaml:"effort"`
	Resume *bool    `yaml:"resume"`
	Fork   *bool    `yaml:"fork"`
	Export *bool    `yaml:"export"`
	Import *bool    `yaml:"import"`
	Native *bool    `yaml:"native"`
}

// The placeholders a `start`, `run`, or `chat.*` argument may carry.
const (
	PlaceholderModel  = "{model}"
	PlaceholderEffort = "{effort}"
	PlaceholderDir    = "{dir}"
	PlaceholderRole   = "{role}"
	PlaceholderID     = "{id}"
	PlaceholderPath   = "{path}"
)

var (
	placeholderRE = regexp.MustCompile(`\{[^{}]*\}`)
	envRefRE      = regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*$`)
	flagPromptRE  = regexp.MustCompile("^" + regexp.QuoteMeta(PromptFlagPref) + `\S+$`)
	verifiedRE    = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
)

func knownPlaceholder(p string) bool {
	switch p {
	case PlaceholderModel, PlaceholderEffort, PlaceholderDir, PlaceholderRole:
		return true
	}
	return false
}

// decode parses one definition file strictly: unknown keys are errors.
func decode(data []byte) (raw, error) {
	var r raw
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil && !errors.Is(err, io.EOF) {
		return raw{}, fmt.Errorf("invalid YAML: %s", oneLine(err.Error()))
	}
	return r, nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", "; ")), " ")
}

// validate checks everything a single file can be checked for on its own.
// start is only required here when the file extends nothing; flatten checks
// the merged result.
func (r raw) validate() error {
	if r.Extends != "" && !roles.ValidName(r.Extends) {
		return fmt.Errorf("extends %q is not a valid CLI name", r.Extends)
	}
	if r.Extends == "" && len(r.Start) == 0 {
		return errors.New("start is required and must not be empty")
	}
	if err := checkPlaceholders("start", r.Start); err != nil {
		return err
	}
	if err := checkPlaceholders("run", r.Run); err != nil {
		return err
	}
	if err := checkPrompt(r.Prompt); err != nil {
		return err
	}
	if err := checkDiscover(r.Discover); err != nil {
		return err
	}
	if err := checkProcess(r.Process); err != nil {
		return err
	}
	if err := checkSkills(r.Skills); err != nil {
		return err
	}
	if err := checkScreen(r.Screen); err != nil {
		return err
	}
	// chat.id's presence is checked after flatten (a child may inherit it);
	// every other structural rule holds for one file on its own.
	if err := checkChatShape(r.Chat.chat()); err != nil {
		return err
	}
	if err := checkRawEvents(r.Events); err != nil {
		return err
	}
	if err := checkStartPrompt(r.StartPrompt); err != nil {
		return err
	}
	if r.Verified != "" && !verifiedRE.MatchString(r.Verified) {
		return fmt.Errorf("verified %q must be a dotted numeric version", r.Verified)
	}
	for role := range r.Roles {
		if !roles.ValidName(role) {
			return fmt.Errorf("roles: %q is not a valid role name", role)
		}
	}
	// A literal value may be a secret, so only the key is ever named.
	for key, val := range r.Env {
		if !envRefRE.MatchString(val) {
			return fmt.Errorf("env %q must be a $NAME reference, not a literal value", key)
		}
	}
	return nil
}

func checkPlaceholders(field string, argv []string) error {
	for _, a := range argv {
		for _, p := range placeholderRE.FindAllString(a, -1) {
			if !knownPlaceholder(p) {
				return fmt.Errorf("%s: unknown placeholder %s (allowed: {model}, {effort}, {dir}, {role})", field, p)
			}
		}
	}
	return nil
}

// checkProcess validates the process facts a definition may carry: the PATH
// executable, the names the running process reports, the interpreter it runs
// under as a script, and the argv that prints its version.
func checkProcess(p *rawProcess) error {
	if p == nil {
		return nil
	}
	if p.Binary == "" || strings.Contains(p.Binary, "/") {
		return errors.New("process.binary is required and must be a bare executable name with no slash")
	}
	for _, comm := range p.Comm {
		if !validProcessName(comm) {
			return fmt.Errorf("process.comm %q must be a non-empty name with no slash or whitespace", comm)
		}
	}
	if p.Host != nil && !validProcessName(*p.Host) {
		return fmt.Errorf("process.host %q must be a non-empty name with no slash or whitespace", *p.Host)
	}
	if p.Version != nil {
		return checkArgvCommand("process.version", p.Version)
	}
	return nil
}

// validProcessName accepts a single process name: no slash, no whitespace.
func validProcessName(name string) bool {
	return name != "" && !strings.Contains(name, "/") && strings.IndexFunc(name, unicode.IsSpace) < 0
}

// envDirRE matches a ${NAME:-default} prefix. It is the only environment form
// a skills.dirs entry may use.
var envDirRE = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*):-(.*?)\}`)

// checkSkills validates the two skills scopes: user directories in the
// expansion grammar, and project directories relative to a repository root.
func checkSkills(s *Skills) error {
	if s == nil {
		return nil
	}
	for _, entry := range s.Dirs {
		if !validSkillDir(entry) {
			return fmt.Errorf("skills.dirs %q must be ~, a ~/ or / path, or ${NAME:-default} with a ~/-, /- or ~-default", entry)
		}
	}
	for _, entry := range s.Project {
		if !validSkillProject(entry) {
			return fmt.Errorf("skills.project %q must be relative: no leading / or ~, no .. segment and no $", entry)
		}
	}
	return nil
}

// validSkillDir accepts one of the three forms, and nothing after it may hold
// another `$`: the single leading ${NAME:-default} is the only environment
// form a user skill directory may use.
func validSkillDir(entry string) bool {
	switch {
	case entry == "~":
		return true
	case strings.HasPrefix(entry, "~/"), strings.HasPrefix(entry, "/"):
		return !strings.Contains(entry, "$")
	}
	m := envDirRE.FindStringSubmatch(entry)
	if m == nil {
		return false
	}
	def := m[2]
	if strings.Contains(def, "$") {
		return false
	}
	if def != "~" && !strings.HasPrefix(def, "~/") && !strings.HasPrefix(def, "/") {
		return false
	}
	return !strings.Contains(entry[len(m[0]):], "$")
}

func validSkillProject(entry string) bool {
	if entry == "" || strings.HasPrefix(entry, "/") || strings.HasPrefix(entry, "~") || strings.Contains(entry, "$") {
		return false
	}
	for _, segment := range strings.Split(entry, "/") {
		if segment == ".." {
			return false
		}
	}
	return true
}

// The valid screen.layouts[].frame values.
var validScreenFrames = []string{"divider", "box", "opencode", "codex", "side-border", "glyph"}

// checkScreen validates the screen patterns. Chip patterns must compile as
// RE2 regular expressions; an error names the field and its index.
func checkScreen(s *Screen) error {
	if s == nil {
		return nil
	}
	if err := checkNonEmpty("screen.composer", s.Composer); err != nil {
		return err
	}
	if err := checkNonEmpty("screen.dialogs", s.Dialogs); err != nil {
		return err
	}
	if err := checkNonEmpty("screen.popups", s.Popups); err != nil {
		return err
	}
	for i, l := range s.Layouts {
		if err := checkScreenLayout(i, l); err != nil {
			return err
		}
	}
	for i, w := range s.Walls {
		if w.Kind == "" || w.Text == "" {
			return fmt.Errorf("screen.walls[%d]: kind and text must not be empty", i)
		}
		if !roles.ValidName(w.Kind) {
			return fmt.Errorf("screen.walls[%d]: %q is not a valid wall kind", i, w.Kind)
		}
	}
	for _, group := range []struct {
		field string
		chips []string
	}{
		{"screen.paste_chips", s.PasteChips},
		{"screen.image_chips", s.ImageChips},
	} {
		for i, pattern := range group.chips {
			if _, err := regexp.Compile(pattern); err != nil {
				return fmt.Errorf("%s[%d]: %v", group.field, i, err)
			}
		}
	}
	return nil
}

func checkScreenLayout(i int, l ScreenLayout) error {
	if !slices.Contains(validScreenFrames, l.Frame) {
		return fmt.Errorf("screen.layouts[%d].frame: %q is not a valid frame (%s)", i, l.Frame, strings.Join(validScreenFrames, ", "))
	}
	if l.Glyph != "" && utf8.RuneCountInString(l.Glyph) != 1 {
		return fmt.Errorf("screen.layouts[%d].glyph: must be a single character", i)
	}
	switch l.Frame {
	case "codex", "side-border", "glyph":
		if l.Glyph == "" {
			return fmt.Errorf("screen.layouts[%d].glyph: required for frame %q", i, l.Frame)
		}
	}
	if l.Indent < 0 {
		return fmt.Errorf("screen.layouts[%d].indent: must not be negative", i)
	}
	if l.WrapMargin < 0 {
		return fmt.Errorf("screen.layouts[%d].wrap_margin: must not be negative", i)
	}
	if len(l.PlaceholderRGB) != 0 {
		if len(l.PlaceholderRGB) != 3 {
			return fmt.Errorf("screen.layouts[%d].placeholder_rgb: must have 3 elements", i)
		}
		for _, c := range l.PlaceholderRGB {
			if c < 0 || c > 255 {
				return fmt.Errorf("screen.layouts[%d].placeholder_rgb: channel %d out of range 0..255", i, c)
			}
		}
	}
	return nil
}

func checkNonEmpty(field string, values []string) error {
	for i, v := range values {
		if v == "" {
			return fmt.Errorf("%s[%d] must not be empty", field, i)
		}
	}
	return nil
}

// The built-in chat readers a definition may name.
const (
	ChatReaderAgy      = "agy"
	ChatReaderClaude   = "claude"
	ChatReaderCodex    = "codex"
	ChatReaderCopilot  = "copilot"
	ChatReaderGemini   = "gemini"
	ChatReaderKimi     = "kimi"
	ChatReaderOpencode = "opencode"
	ChatReaderPi       = "pi"
)

// ChatLocateReaders lists the readers chat.locate may name, in the order
// error messages print them.
var ChatLocateReaders = []string{ChatReaderAgy, ChatReaderClaude, ChatReaderCodex, ChatReaderCopilot, ChatReaderGemini, ChatReaderKimi, ChatReaderPi}

// ChatLiveReaders lists the readers chat.live may name.
var ChatLiveReaders = []string{ChatReaderClaude}

// ChatExportReaders lists the readers chat.export may name.
var ChatExportReaders = []string{ChatReaderAgy, ChatReaderClaude, ChatReaderCodex, ChatReaderCopilot, ChatReaderKimi, ChatReaderOpencode, ChatReaderPi}

// ChatImportReaders lists the readers chat.import may name.
var ChatImportReaders = []string{ChatReaderClaude, ChatReaderCodex, ChatReaderCopilot, ChatReaderPi}

// checkChatShape validates a chat's structure. It does not require chat.id;
// the merged definition must set one when any other key is present.
func checkChatShape(c *Chat) error {
	if c == nil {
		return nil
	}
	if c.ID != "" {
		if _, err := compileChatID(c.ID); err != nil {
			return fmt.Errorf("chat.id: %v", err)
		}
	}
	if c.Locate != nil {
		if (c.Locate.Reader == "") == (c.Locate.Export == nil) {
			return errors.New("chat.locate must set exactly one of reader or export")
		}
		if c.Locate.Reader != "" && !slices.Contains(ChatLocateReaders, c.Locate.Reader) {
			return fmt.Errorf("chat.locate.reader %q is not a known reader (known: %s)", c.Locate.Reader, strings.Join(ChatLocateReaders, ", "))
		}
		if c.Locate.Export != nil {
			if err := checkChatArgv("chat.locate.export", c.Locate.Export); err != nil {
				return err
			}
		}
	}
	if c.Live != nil && !slices.Contains(ChatLiveReaders, c.Live.Reader) {
		return fmt.Errorf("chat.live.reader %q is not a known reader (known: %s)", c.Live.Reader, strings.Join(ChatLiveReaders, ", "))
	}
	if c.Export != nil && !slices.Contains(ChatExportReaders, c.Export.Reader) {
		return fmt.Errorf("chat.export.reader %q is not a known reader (known: %s)", c.Export.Reader, strings.Join(ChatExportReaders, ", "))
	}
	if c.Import != nil && !slices.Contains(ChatImportReaders, c.Import.Reader) {
		return fmt.Errorf("chat.import.reader %q is not a known reader (known: %s)", c.Import.Reader, strings.Join(ChatImportReaders, ", "))
	}
	if c.Resume != nil {
		if err := checkChatArgv("chat.resume", c.Resume); err != nil {
			return err
		}
	}
	if len(c.Fork) > 0 {
		if err := checkForkArgv("chat.fork", c.Fork); err != nil {
			return err
		}
	}
	if c.ForkCreate.Configured() {
		if err := checkForkCreate(c.ForkCreate); err != nil {
			return err
		}
	}
	if len(c.Fork) > 0 && c.ForkCreate.Configured() {
		return errors.New("chat must not set both fork and fork_create")
	}
	return nil
}

// checkForkArgv validates chat.fork: a command containing either {id} or {path}
// (not both) and no other placeholder.
func checkForkArgv(field string, argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return fmt.Errorf("%s must be a command: a non-empty list whose first element is not empty", field)
	}
	hasID, hasPath := false, false
	for _, a := range argv {
		for _, p := range placeholderRE.FindAllString(a, -1) {
			switch p {
			case PlaceholderID:
				hasID = true
			case PlaceholderPath:
				hasPath = true
			default:
				return fmt.Errorf("%s: %s is not allowed (only {id} or {path})", field, p)
			}
		}
	}
	if hasID && hasPath {
		return fmt.Errorf("%s must use {id} or {path}, not both", field)
	}
	if !hasID && !hasPath {
		return fmt.Errorf("%s must contain {id} or {path}", field)
	}
	return nil
}

// checkForkCreate validates chat.fork_create: either a built-in native store
// cloner (reader) or a pre-launch command (argv + exactly one of id_pattern or
// id_json).
func checkForkCreate(f *ChatForkCreate) error {
	hasReader := f.Reader != ""
	hasArgv := f.Argv != nil
	if hasReader && hasArgv {
		return errors.New("chat.fork_create must set reader or argv, not both")
	}
	if !hasReader && !hasArgv {
		return errors.New("chat.fork_create must set reader or argv")
	}
	if hasReader {
		if !slices.Contains(ChatImportReaders, f.Reader) {
			return fmt.Errorf("chat.fork_create.reader %q is not a known reader (known: %s)", f.Reader, strings.Join(ChatImportReaders, ", "))
		}
		if f.IDPattern != "" || f.IDJSON != "" {
			return errors.New("chat.fork_create with reader must not set id_pattern or id_json")
		}
		return nil
	}
	if err := checkForkCreateArgv("chat.fork_create.argv", f.Argv); err != nil {
		return err
	}
	hasPat, hasJSON := f.IDPattern != "", f.IDJSON != ""
	if hasPat && hasJSON {
		return errors.New("chat.fork_create must set id_pattern or id_json, not both")
	}
	if !hasPat && !hasJSON {
		return errors.New("chat.fork_create with argv must set id_pattern or id_json")
	}
	if hasPat {
		re, err := regexp.Compile(f.IDPattern)
		if err != nil {
			return fmt.Errorf("chat.fork_create.id_pattern: %v", err)
		}
		if re.NumSubexp() < 1 {
			return errors.New("chat.fork_create.id_pattern must contain at least one capture group")
		}
	}
	if hasJSON && !validJSONPath(f.IDJSON) {
		return fmt.Errorf("chat.fork_create.id_json %q must be a dot-separated field path", f.IDJSON)
	}
	return nil
}

func validJSONPath(path string) bool {
	if path == "" {
		return false
	}
	for _, seg := range strings.Split(path, ".") {
		if seg == "" || strings.IndexFunc(seg, unicode.IsSpace) >= 0 {
			return false
		}
	}
	return true
}

// compileChatID compiles a chat-id grammar into a full-string match. The
// whole expression is wrapped in ^(?:…)$ — an alternation anchored on
// opposite ends (^a|b$) must not admit partial ids, so the wrap is not
// conditional on the first and last characters.
func compileChatID(pattern string) (*regexp.Regexp, error) {
	anchored := "^(?:" + pattern + ")$"
	re, err := regexp.Compile(anchored)
	if err != nil {
		return nil, fmt.Errorf("%q is not a valid RE2 pattern: %v", pattern, err)
	}
	return re, nil
}

// checkChatArgv validates a chat argv: a command that contains {id} and no
// other placeholder.
func checkChatArgv(field string, argv []string) error {
	return checkIDArgv(field, argv, false)
}

// checkForkCreateArgv validates chat.fork_create.argv: like checkChatArgv, and
// also permits a standalone "{}" literal argument (empty JSON request body,
// e.g. `opencode api ... --data {}`).
func checkForkCreateArgv(field string, argv []string) error {
	return checkIDArgv(field, argv, true)
}

func checkIDArgv(field string, argv []string, allowEmptyJSON bool) error {
	if len(argv) == 0 || argv[0] == "" {
		return fmt.Errorf("%s must be a command: a non-empty list whose first element is not empty", field)
	}
	found := false
	for _, a := range argv {
		if allowEmptyJSON && a == "{}" {
			continue
		}
		for _, p := range placeholderRE.FindAllString(a, -1) {
			if p != PlaceholderID {
				return fmt.Errorf("%s: %s is not allowed (only {id})", field, p)
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%s must contain {id}", field)
	}
	return nil
}

func checkStartPrompt(p string) error {
	switch {
	case p == "", p == PromptArgument, flagPromptRE.MatchString(p):
		return nil
	}
	return fmt.Errorf("start_prompt %q must be argument or flag:<name>", p)
}

func checkPrompt(p string) error {
	switch {
	case p == "", p == PromptStdin, p == PromptArgument, flagPromptRE.MatchString(p):
		return nil
	}
	return fmt.Errorf("prompt %q must be stdin, argument or flag:<name>", p)
}

// The built-in discovery readers a definition's `discover.reader` may name.
const (
	ReaderAgy    = "agy"
	ReaderClaude = "claude"
	ReaderCodex  = "codex"
	ReaderKimi   = "kimi"
	ReaderPi     = "pi"
)

// Readers lists the known readers, in the order error messages name them.
var Readers = []string{ReaderAgy, ReaderClaude, ReaderCodex, ReaderKimi, ReaderPi}

// checkDiscover validates one `discover` value: exactly one of a known reader
// or a command, with no placeholders in the command. An empty value (`{}`) is
// valid and means no discovery.
func checkDiscover(d *Discover) error {
	if d == nil {
		return nil
	}
	if d.Reader != "" && d.Argv != nil {
		return errors.New("discover must set reader or argv, not both")
	}
	if d.Reader != "" && !slices.Contains(Readers, d.Reader) {
		return fmt.Errorf("discover.reader %q is not a known reader (known: %s)", d.Reader, strings.Join(Readers, ", "))
	}
	if d.Argv == nil {
		return nil
	}
	return checkArgvCommand("discover.argv", d.Argv)
}

// checkArgvCommand validates a command list that takes no placeholders. The
// field name leads every message, so each caller keeps its own diagnosis.
func checkArgvCommand(field string, argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return fmt.Errorf("%s must be a command: a non-empty list whose first element is not empty", field)
	}
	for _, a := range argv {
		if p := placeholderRE.FindString(a); p != "" {
			return fmt.Errorf("%s: %s is not allowed (%s takes no placeholders)", field, p, field)
		}
	}
	return nil
}
