// Package clis loads and validates agent CLI definitions: one YAML file per
// CLI, shipped inside the binary or supplied by the user.
package clis

import (
	"regexp"

	"github.com/sahil87/gig/internal/roles"
)

// Source says where a definition came from.
const (
	SourceShipped = "shipped"
	SourceUser    = "user"
)

// Prompt delivery modes (the `prompt` key).
const (
	PromptStdin    = "stdin"
	PromptArgument = "argument"
	PromptFlagPref = "flag:"
)

// RoleEntry is a CLI's default model and effort for one role. Empty means the
// CLI's own default applies.
type RoleEntry struct {
	Model  string `yaml:"model,omitempty" json:"model,omitempty"`
	Effort string `yaml:"effort,omitempty" json:"effort,omitempty"`
}

// Can describes what a CLI supports. Resume, Fork, Export and Import are
// derived from chat.* rather than written by a definition.
type Can struct {
	Run    bool     `yaml:"run" json:"run"`
	Effort []string `yaml:"effort,omitempty" json:"effort,omitempty"`
	Resume bool     `yaml:"resume" json:"resume"`
	Fork   bool     `yaml:"fork" json:"fork"`
	Export bool     `yaml:"export" json:"export"`
	Import bool     `yaml:"import" json:"import"`
	Native bool     `yaml:"native" json:"native"`
}

// ChatLocate says how a CLI's chats are located: a built-in reader, or the
// CLI's own export command with {id} substituted.
type ChatLocate struct {
	Reader string   `yaml:"reader,omitempty" json:"reader,omitempty"`
	Export []string `yaml:"export,omitempty" json:"export,omitempty"`
}

// ChatReader names one built-in reader (used by chat.live, chat.export, chat.import).
type ChatReader struct {
	Reader string `yaml:"reader" json:"reader"`
}

// ChatForkCreate says how gig creates a forked session before launching the
// CLI with chat.resume: either a built-in native store cloner (Reader) or a
// pre-launch command (Argv) whose stdout yields the new chat id via IDPattern
// (RE2 capture group 1) or IDJSON (dotted JSON path).
type ChatForkCreate struct {
	Reader    string   `yaml:"reader,omitempty" json:"reader,omitempty"`
	Argv      []string `yaml:"argv,omitempty" json:"argv,omitempty"`
	IDPattern string   `yaml:"id_pattern,omitempty" json:"id_pattern,omitempty"`
	IDJSON    string   `yaml:"id_json,omitempty" json:"id_json,omitempty"`
}

// Configured reports whether f specifies any fork_create fields.
func (f *ChatForkCreate) Configured() bool {
	return f != nil && (f.Reader != "" || f.Argv != nil || f.IDPattern != "" || f.IDJSON != "")
}

// Chat is a CLI's chat facts: the id grammar and how to locate, list, export,
// import, resume and fork a chat.
type Chat struct {
	ID         string          `yaml:"id,omitempty" json:"id,omitempty"`
	Locate     *ChatLocate     `yaml:"locate,omitempty" json:"locate,omitempty"`
	Live       *ChatReader     `yaml:"live,omitempty" json:"live,omitempty"`
	Export     *ChatReader     `yaml:"export,omitempty" json:"export,omitempty"`
	Import     *ChatReader     `yaml:"import,omitempty" json:"import,omitempty"`
	Resume     []string        `yaml:"resume,omitempty" json:"resume,omitempty"`
	Fork       []string        `yaml:"fork,omitempty" json:"fork,omitempty"`
	ForkCreate *ChatForkCreate `yaml:"fork_create,omitempty" json:"fork_create,omitempty"`
}

// Discover says how a CLI's models are discovered: by one of the built-in
// readers (Reader) or by running a command (Argv). Exactly one is set.
type Discover struct {
	Reader string   `yaml:"reader,omitempty" json:"reader,omitempty"`
	Argv   []string `yaml:"argv,omitempty" json:"argv,omitempty"`
}

// Configured reports whether d specifies a discovery reader or command.
func (d *Discover) Configured() bool {
	return d != nil && (d.Reader != "" || d.Argv != nil)
}

// Process describes the executable a CLI runs as. Comm and Version carry
// their defaults ([binary] and [binary, --version]) once flattened.
type Process struct {
	Binary  string   `yaml:"binary" json:"binary"`
	Comm    []string `yaml:"comm,omitempty" json:"comm,omitempty"`
	Host    string   `yaml:"host,omitempty" json:"host,omitempty"`
	Version []string `yaml:"version,omitempty" json:"version,omitempty"`
}

// Skills says where a CLI loads skills from. Dirs are user-scope entries in
// the grammar ~, ~/…, /… or ${NAME:-<default>}…; Project entries are relative
// to a repository root. Both are expanded at call time (see SkillDirsFor).
type Skills struct {
	Dirs    []string `yaml:"dirs,omitempty" json:"dirs,omitempty"`
	Project []string `yaml:"project,omitempty" json:"project,omitempty"`
}

// The moment vocabulary: the points in an agent's turn a CLI can run a command
// at. This is the closed list; an unknown moment key is a validation error.
const (
	MomentSessionStart = "session_start"
	MomentTurnStart    = "turn_start"
	MomentToolStart    = "tool_start"
	MomentToolEnd      = "tool_end"
	MomentWaiting      = "waiting"
	MomentIdle         = "idle"
	MomentSessionEnd   = "session_end"
)

// Moments lists the vocabulary in display order (the order `gig events` prints).
var Moments = []string{
	MomentSessionStart, MomentTurnStart, MomentToolStart, MomentToolEnd,
	MomentWaiting, MomentIdle, MomentSessionEnd,
}

// EventHook maps one native CLI event (with an optional matcher) to a moment.
type EventHook struct {
	Event   string `yaml:"event" json:"event"`
	Matcher string `yaml:"matcher,omitempty" json:"matcher,omitempty"`
}

// EventPayload describes the CLI's hook stdin. Every field is optional.
type EventPayload struct {
	ChatField      string   `yaml:"chat_field,omitempty" json:"chat_field,omitempty"`
	MidTurnSources []string `yaml:"mid_turn_sources,omitempty" json:"mid_turn_sources,omitempty"`
	IdleField      string   `yaml:"idle_field,omitempty" json:"idle_field,omitempty"`
}

// EventInstaller names the built-in installer that writes a CLI's config.
type EventInstaller struct {
	Reader string `yaml:"reader" json:"reader"`
}

// Events is a CLI's lifecycle-event facts: how to write its hook config, where,
// which native events mean which moments, and what its hook payload carries.
type Events struct {
	Installer *EventInstaller        `yaml:"installer" json:"installer"`
	Path      string                 `yaml:"path" json:"path"`
	Moments   map[string][]EventHook `yaml:"moments" json:"moments"`
	Payload   *EventPayload          `yaml:"payload,omitempty" json:"payload,omitempty"`
	Reply     string                 `yaml:"reply,omitempty" json:"reply,omitempty"`
	Note      string                 `yaml:"note,omitempty" json:"note,omitempty"`
}

// Wall is a notice that blocks input although the composer still draws.
type Wall struct {
	Kind string `yaml:"kind" json:"kind"`
	Text string `yaml:"text" json:"text"`
}

// ScreenLayout describes one composer input geometry a CLI draws.
type ScreenLayout struct {
	Frame              string `yaml:"frame" json:"frame"`
	Glyph              string `yaml:"glyph,omitempty" json:"glyph,omitempty"`
	Indent             int    `yaml:"indent,omitempty" json:"indent,omitempty"`
	WrapMargin         int    `yaml:"wrap_margin,omitempty" json:"wrap_margin,omitempty"`
	TopMarker          string `yaml:"top_marker,omitempty" json:"top_marker,omitempty"`
	BottomMarker       string `yaml:"bottom_marker,omitempty" json:"bottom_marker,omitempty"`
	StatusTop          bool   `yaml:"status_top,omitempty" json:"status_top,omitempty"`
	ScrollBorders      bool   `yaml:"scroll_borders,omitempty" json:"scroll_borders,omitempty"`
	DimBorderKeepsText bool   `yaml:"dim_border_keeps_text,omitempty" json:"dim_border_keeps_text,omitempty"`
	PlaceholderRGB     []int  `yaml:"placeholder_rgb,omitempty" json:"placeholder_rgb,omitempty"`
}

// Screen describes what a CLI's screen looks like. PasteChips and ImageChips
// are RE2 patterns matched against a capture with all whitespace removed.
type Screen struct {
	Composer   []string       `yaml:"composer,omitempty" json:"composer,omitempty"`
	Layouts    []ScreenLayout `yaml:"layouts,omitempty" json:"layouts,omitempty"`
	Dialogs    []string       `yaml:"dialogs,omitempty" json:"dialogs,omitempty"`
	Walls      []Wall         `yaml:"walls,omitempty" json:"walls,omitempty"`
	PasteChips []string       `yaml:"paste_chips,omitempty" json:"paste_chips,omitempty"`
	ImageChips []string       `yaml:"image_chips,omitempty" json:"image_chips,omitempty"`
	Popups     []string       `yaml:"popups,omitempty" json:"popups,omitempty"`
}

// Definition is one agent CLI definition after `extends` has been flattened.
type Definition struct {
	Name        string
	Source      string
	Path        string // user definitions only
	Description string
	Extends     string
	Start       []string
	Run         []string // empty when the CLI has no headless form
	Prompt      string
	Roles       map[string]RoleEntry
	Can         Can
	Env         map[string]string // $NAME references, never values
	SkillPrefix string
	Discover    *Discover // nil when the CLI has no model discovery
	Process     *Process  // nil when the definition carries no process facts
	Skills      *Skills   // nil when the definition says nothing about skills
	Screen      *Screen   // nil when the definition has no screen patterns
	Chat        *Chat     // nil when the definition carries no chat facts
	Events      *Events   // nil when the definition carries no lifecycle events
	StartPrompt string    // "", "argument" or "flag:<name>"
	Verified    string    // the CLI version these facts were last checked against

	chatIDRe *regexp.Regexp // compiled chat.id, anchored; nil without a chat
}

// ChatIDMatches reports whether id satisfies the definition's chat.id grammar.
// The hard code floor is applied separately, in front of every path or argv.
func (d *Definition) ChatIDMatches(id string) bool {
	return d.chatIDRe != nil && d.chatIDRe.MatchString(id)
}

// RoleEntry returns the role's entry, or its parent's when the role has no entry.
func (d *Definition) RoleEntry(role string) RoleEntry {
	if entry, ok := d.Roles[role]; ok {
		return entry
	}
	if parent := roles.Parent(role); parent != "" {
		return d.Roles[parent]
	}
	return RoleEntry{}
}

// Summary is the one-line view `gig clis` lists: enough to pick a CLI.
type Summary struct {
	Name        string `json:"name"`
	Source      string `json:"source"`
	Path        string `json:"path,omitempty"`
	Description string `json:"description"`
	Extends     string `json:"extends,omitempty"`
	Can         Can    `json:"can"`
	Installed   bool   `json:"installed"`
}

// Summary returns the list view of d.
func (d *Definition) Summary() Summary {
	return Summary{Name: d.Name, Source: d.Source, Path: d.Path, Description: d.Description, Extends: d.Extends, Can: d.Can}
}

// Full is the `gig clis show` view: the flattened definition with its
// placeholders left unsubstituted.
type Full struct {
	Name        string               `json:"name"`
	Source      string               `json:"source"`
	Path        string               `json:"path,omitempty"`
	Description string               `json:"description"`
	Extends     string               `json:"extends,omitempty"`
	Start       []string             `json:"start"`
	Run         []string             `json:"run,omitempty"`
	Prompt      string               `json:"prompt"`
	Roles       map[string]RoleEntry `json:"roles"`
	Can         Can                  `json:"can"`
	Env         map[string]string    `json:"env"`
	SkillPrefix string               `json:"skill_prefix"`
	Discover    *Discover            `json:"discover,omitempty"`
	Process     *Process             `json:"process,omitempty"`
	Skills      *Skills              `json:"skills,omitempty"`
	Screen      *Screen              `json:"screen,omitempty"`
	Chat        *Chat                `json:"chat,omitempty"`
	Events      *Events              `json:"events,omitempty"`
	StartPrompt string               `json:"start_prompt,omitempty"`
	Verified    string               `json:"verified,omitempty"`
	Installed   bool                 `json:"installed"`
}

// Full returns the show view of d.
func (d *Definition) Full() Full {
	return Full{
		Name: d.Name, Source: d.Source, Path: d.Path, Description: d.Description,
		Extends: d.Extends, Start: d.Start, Run: d.Run, Prompt: d.Prompt,
		Roles: d.Roles, Can: d.Can, Env: d.Env, SkillPrefix: d.SkillPrefix,
		Discover: d.Discover, Process: d.Process, Skills: d.Skills, Screen: d.Screen,
		Chat: d.Chat, Events: d.Events, StartPrompt: d.StartPrompt, Verified: d.Verified,
	}
}

// YAMLView is the flattened definition as the human `clis show` prints it
// (the name and source go in a comment line above it).
type YAMLView struct {
	Description string               `yaml:"description"`
	Extends     string               `yaml:"extends,omitempty"`
	Start       []string             `yaml:"start"`
	Run         []string             `yaml:"run,omitempty"`
	Prompt      string               `yaml:"prompt"`
	Roles       map[string]RoleEntry `yaml:"roles,omitempty"`
	Can         Can                  `yaml:"can"`
	Env         map[string]string    `yaml:"env,omitempty"`
	SkillPrefix string               `yaml:"skill_prefix"`
	Discover    *Discover            `yaml:"discover,omitempty"`
	Process     *Process             `yaml:"process,omitempty"`
	Skills      *Skills              `yaml:"skills,omitempty"`
	Screen      *Screen              `yaml:"screen,omitempty"`
	Chat        *Chat                `yaml:"chat,omitempty"`
	Events      *Events              `yaml:"events,omitempty"`
	StartPrompt string               `yaml:"start_prompt,omitempty"`
	Verified    string               `yaml:"verified,omitempty"`
}

// YAMLView returns the printable form of d.
func (d *Definition) YAMLView() YAMLView {
	return YAMLView{
		Description: d.Description, Extends: d.Extends, Start: d.Start, Run: d.Run,
		Prompt: d.Prompt, Roles: d.Roles, Can: d.Can, Env: d.Env,
		SkillPrefix: d.SkillPrefix, Discover: d.Discover, Process: d.Process,
		Skills: d.Skills, Screen: d.Screen, Chat: d.Chat, Events: d.Events,
		StartPrompt: d.StartPrompt, Verified: d.Verified,
	}
}
