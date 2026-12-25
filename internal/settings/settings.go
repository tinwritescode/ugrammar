// Package settings is the user's configuration and its file. The API key is never part of it: that
// lives in the Keychain.
package settings

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/tinwritescode/ugrammar/internal/atomicfile"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/text"
)

// Tone is a way to rewrite text. "" (null in JSON) only fixes errors.
type Tone string

const (
	NoTone   Tone = ""
	Natural  Tone = "natural" // clearer, more fluent wording in the writer's own tone
	Formal   Tone = "formal"
	Friendly Tone = "friendly"
	Short    Tone = "short"
	// Translate is a one-off pick, never a saved style: English becomes ExplainLang, anything else becomes English.
	Translate Tone = "translate"
)

var Tones = []Tone{Natural, Formal, Friendly, Short, Translate}

// MarshalJSON writes "no tone" as null, as the UI and settings.json expect.
func (t Tone) MarshalJSON() ([]byte, error) { return nullable(string(t)) }

type Mod string

const (
	Cmd   Mod = "cmd"
	Alt   Mod = "alt"
	Ctrl  Mod = "ctrl"
	Shift Mod = "shift"
)

var Mods = []Mod{Cmd, Alt, Ctrl, Shift}

// Provider is the engine that fixes the text.
type Provider string

const (
	// OpenAI is any OpenAI-compatible endpoint (Endpoint, Model, Keychain API key).
	OpenAI Provider = "openai"
	// ClaudeCLI is the local claude CLI with the user's Claude subscription (ClaudeModel, ClaudePath).
	ClaudeCLI Provider = "claudeCli"
)

var Providers = []Provider{OpenAI, ClaudeCLI}

type Hotkey struct {
	Key  string `json:"key"` // A-Z
	Mods []Mod  `json:"mods"`
}

// Label is the hotkey as macOS writes it, like ⌥⌘G.
func (h Hotkey) Label() string {
	symbols := map[Mod]string{Cmd: "⌘", Alt: "⌥", Ctrl: "⌃", Shift: "⇧"}
	s := ""
	for _, m := range h.Mods {
		s += symbols[m]
	}
	return s + h.Key
}

// Settings is written to settings.json in field order. Treat values as read-only: copies share slices and maps.
type Settings struct {
	Endpoint  string `json:"endpoint"`
	Model     string `json:"model"`
	TimeoutMs int    `json:"timeoutMs"`
	// Words the engine never changes.
	Dictionary []string `json:"dictionary"`
	// Bundle ids.
	ExcludedApps []string `json:"excludedApps"`
	Hotkey       Hotkey   `json:"hotkey"`
	Paused       bool     `json:"paused"`
	// A short reason per fix (slower).
	Explain bool `json:"explain"`
	// Check each sentence when its end is typed.
	AutoCheck bool `json:"autoCheck"`
	// The hotkey replaces at once, with no popover (⌘Z undoes).
	QuickFix bool `json:"quickFix"`
	// Writing style every fix uses; none only fixes errors.
	Style Tone `json:"style" ts:"nullable"`
	// Bundle id -> that app's own style, used instead of Style.
	AppStyles map[string]Tone `json:"appStyles"`
	// Language of the per-fix reasons.
	ExplainLang          string   `json:"explainLang"`
	FirstRunAcknowledged bool     `json:"firstRunAcknowledged"`
	Provider             Provider `json:"provider"`
	// --model for the claude CLI.
	ClaudeModel string `json:"claudeModel"`
	// The claude CLI; empty finds it in the usual install places.
	ClaudePath string `json:"claudePath"`
	// UI language; none until the user picks one on launch.
	Language Language `json:"language" ts:"nullable"`
	// Accessibility was trusted at least once; a later loss is then stale (needs a reset), not never granted.
	AccessibilityEverGranted bool `json:"accessibilityEverGranted"`
}

// Language is an i18n.Lang that may not be picked yet, which JSON writes as null.
type Language i18n.Lang

func (l Language) MarshalJSON() ([]byte, error) { return nullable(string(l)) }

func nullable(s string) ([]byte, error) {
	if s == "" {
		return []byte("null"), nil
	}
	return json.Marshal(s)
}

func (s Settings) Lang() i18n.Lang {
	if s.Language == "" {
		return i18n.EN
	}
	return i18n.Lang(s.Language)
}

func (s Settings) Strings() *i18n.Strings { return i18n.For(s.Lang()) }

func Default() Settings {
	return Settings{
		Endpoint:   "http://localhost:20128/v1",
		Model:      "xpiki/gpt-6.1-sol",
		TimeoutMs:  10_000,
		Dictionary: []string{},
		ExcludedApps: []string{
			"com.1password.1password",
			"com.agilebits.onepassword7",
			"com.bitwarden.desktop",
			"com.apple.keychainaccess",
			"com.apple.Passwords",
			"com.apple.Terminal",
			"com.googlecode.iterm2",
			"com.mitchellh.ghostty",
			"dev.warp.Warp-Stable",
		},
		Hotkey:      Hotkey{Key: "G", Mods: []Mod{Alt, Cmd}},
		Explain:     true,
		AppStyles:   map[string]Tone{},
		ExplainLang: "Vietnamese",
		Provider:    OpenAI,
		ClaudeModel: "haiku",
	}
}

// Patch is a partial settings object as the UI sends it: camelCase keys, JSON values.
type Patch map[string]any

// fromJSON reads each field on its own, so one bad value costs only itself. Unknown keys are dropped.
func fromJSON(r map[string]any) Settings {
	s := Default()
	str := func(key string, into *string) {
		if v, ok := r[key].(string); ok && text.Trim(v) != "" {
			*into = text.Trim(v)
		}
	}
	flag := func(key string, into *bool) {
		if v, ok := r[key].(bool); ok {
			*into = v
		}
	}
	str("endpoint", &s.Endpoint)
	s.Endpoint = strings.TrimRight(s.Endpoint, "/")
	str("model", &s.Model)
	if t, ok := r["timeoutMs"].(float64); ok && t >= 1000 && t <= 120_000 {
		s.TimeoutMs = int(math.Round(t))
	}
	if l, ok := words(r["dictionary"]); ok {
		s.Dictionary = l
	}
	if l, ok := words(r["excludedApps"]); ok {
		s.ExcludedApps = l
	}
	if h, ok := hotkey(r["hotkey"]); ok {
		s.Hotkey = h
	}
	flag("paused", &s.Paused)
	flag("explain", &s.Explain)
	flag("autoCheck", &s.AutoCheck)
	flag("quickFix", &s.QuickFix)
	s.Style, _ = style(r["style"])
	if m, ok := r["appStyles"].(map[string]any); ok {
		for id, v := range m {
			if t, ok := style(v); ok && text.Trim(id) != "" {
				s.AppStyles[text.Trim(id)] = t
			}
		}
	}
	str("explainLang", &s.ExplainLang)
	flag("firstRunAcknowledged", &s.FirstRunAcknowledged)
	if p, ok := oneOf(r["provider"], Providers); ok {
		s.Provider = p
	}
	str("claudeModel", &s.ClaudeModel)
	str("claudePath", &s.ClaudePath)
	if l, ok := oneOf(r["language"], i18n.Langs); ok {
		s.Language = Language(l)
	}
	flag("accessibilityEverGranted", &s.AccessibilityEverGranted)
	return s
}

func oneOf[T ~string](v any, known []T) (T, bool) {
	s, ok := v.(string)
	if !ok || !slices.Contains(known, T(s)) {
		return "", false
	}
	return T(s), true
}

// ParseTone reads a tone the UI or a menu names.
func ParseTone(id string) (Tone, bool) { return oneOf(id, Tones) }

// style accepts null as "errors only"; Translate is not a style.
func style(v any) (Tone, bool) {
	if v == nil {
		return NoTone, true
	}
	t, ok := oneOf(v, Tones)
	if t == Translate {
		return NoTone, false
	}
	return t, ok
}

// words trims, and drops blanks and case-insensitive repeats.
func words(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out, seen := []string{}, map[string]bool{}
	for _, item := range list {
		w, _ := item.(string)
		w = text.Trim(w)
		if key := strings.ToLower(w); w != "" && !seen[key] {
			seen[key] = true
			out = append(out, w)
		}
	}
	return out, true
}

func hotkey(v any) (Hotkey, bool) {
	m, _ := v.(map[string]any)
	key, _ := m["key"].(string)
	key = strings.ToUpper(key)
	mods, _ := m["mods"].([]any)
	if len(key) != 1 || key[0] < 'A' || key[0] > 'Z' || len(mods) == 0 {
		return Hotkey{}, false
	}
	h := Hotkey{Key: key}
	for _, x := range mods {
		mod, ok := oneOf(x, Mods)
		if !ok {
			return Hotkey{}, false
		}
		h.Mods = append(h.Mods, mod)
	}
	return h, true
}

// With is s with the patch merged over it and normalized.
func (s Settings) With(p Patch) Settings {
	return fromJSON(merge(toMap(s), toMap(p)))
}

func merge(base, over map[string]any) map[string]any {
	for k, v := range over {
		base[k] = v
	}
	return base
}

// toMap goes through JSON so typed values (Tone, []string…) read like ones that came from the UI.
func toMap(v any) map[string]any {
	b, err := json.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	return m
}

// Store keeps the settings in <dir>/settings.json. Safe for concurrent use.
type Store struct {
	path string
	mu   sync.Mutex
	data Settings
}

// Open reads the saved settings; a missing or corrupt file gives the defaults.
func Open(dir string) *Store {
	s := &Store{path: filepath.Join(dir, "settings.json")}
	var saved map[string]any
	if b, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(b, &saved)
	}
	s.data = fromJSON(saved)
	return s
}

func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data
}

// Update saves the patched settings and returns the values before and after. When saving fails nothing
// changes: memory never holds settings a restart would lose.
func (s *Store) Update(p Patch) (before, after Settings, err error) {
	return s.Edit(func(Settings) Patch { return p })
}

// Edit is Update for a patch that depends on the current settings, with no write in between.
func (s *Store) Edit(patch func(Settings) Patch) (before, after Settings, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before = s.data
	next := before.With(patch(before))
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err = enc.Encode(next); err != nil {
		return before, before, err
	}
	if err = atomicfile.Write(s.path, b.Bytes()); err != nil {
		return before, before, err
	}
	s.data = next
	return before, next, nil
}
