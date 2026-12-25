package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func parse(t *testing.T, js string) Settings {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		t.Fatal(err)
	}
	return fromJSON(m)
}

func update(t *testing.T, s *Store, p Patch) Settings {
	t.Helper()
	_, after, err := s.Update(p)
	if err != nil {
		t.Fatal(err)
	}
	return after
}

func TestMissingOrCorruptFileGivesDefaults(t *testing.T) {
	dir := t.TempDir()
	if got := Open(dir).Get(); !reflect.DeepEqual(got, Default()) {
		t.Errorf("no file: %+v", got)
	}
	for _, junk := range []string{"{not json", "[1,2]", "null", ""} {
		os.WriteFile(filepath.Join(dir, "settings.json"), []byte(junk), 0o644)
		if got := Open(dir).Get(); !reflect.DeepEqual(got, Default()) {
			t.Errorf("%q: %+v", junk, got)
		}
	}
}

// The file must stay byte-for-byte what earlier versions wrote, so either can read the other's.
func TestFileFormat(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	update(t, s, Patch{"excludedApps": []string{}, "hotkey": map[string]any{"key": "k", "mods": []string{"cmd"}}, "apiKey": "secret", "endpoint": "http://x/v1?a=1&b=<2>"})
	want := `{
  "endpoint": "http://x/v1?a=1&b=<2>",
  "model": "xpiki/gpt-6.1-sol",
  "timeoutMs": 10000,
  "dictionary": [],
  "excludedApps": [],
  "hotkey": {
    "key": "K",
    "mods": [
      "cmd"
    ]
  },
  "paused": false,
  "explain": true,
  "autoCheck": false,
  "quickFix": false,
  "style": null,
  "appStyles": {},
  "explainLang": "Vietnamese",
  "firstRunAcknowledged": false,
  "provider": "openai",
  "claudeModel": "haiku",
  "claudePath": "",
  "language": null,
  "accessibilityEverGranted": false
}
`
	got, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil || string(got) != want {
		t.Errorf("err %v, file:\n%s", err, got)
	}
	if again := Open(dir).Get(); !reflect.DeepEqual(again, s.Get()) {
		t.Errorf("reloaded %+v, want %+v", again, s.Get())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) > 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func TestFailedWriteKeepsTheSavedSettings(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	os.WriteFile(blocker, nil, 0o644)
	s := Open(blocker)
	if _, after, err := s.Update(Patch{"model": "lost"}); err == nil || after.Model != Default().Model {
		t.Errorf("err %v, model %q", err, after.Model)
	}
	if s.Get().Model != Default().Model {
		t.Error("memory holds settings that were not saved")
	}
}

func TestBadValuesCostOnlyThemselves(t *testing.T) {
	n := parse(t, `{"endpoint":"http://a/v1/","model":5,"dictionary":[" a ",3,"A",""],"paused":"yes","timeoutMs":-1,"provider":"gemini","claudeModel":" sonnet ","claudePath":3,"language":"fr"}`)
	if n.Endpoint != "http://a/v1" || n.Model != Default().Model || !reflect.DeepEqual(n.Dictionary, []string{"a"}) ||
		n.Paused || n.TimeoutMs != 10_000 || n.Provider != OpenAI || n.ClaudeModel != "sonnet" || n.ClaudePath != "" || n.Language != "" {
		t.Errorf("%+v", n)
	}
	for _, hk := range []string{`{"key":"??","mods":[]}`, `{"key":"a","mods":["cmd","meta"]}`, `{"key":"1","mods":["cmd"]}`, `{"key":"a","mods":[]}`, `7`} {
		if got := parse(t, `{"hotkey":`+hk+`}`).Hotkey; !reflect.DeepEqual(got, Default().Hotkey) {
			t.Errorf("hotkey %s = %+v", hk, got)
		}
	}
}

func TestStyles(t *testing.T) {
	for js, want := range map[string]Tone{`"formal"`: Formal, `"natural"`: Natural, `"pirate"`: NoTone, `"translate"`: NoTone, `null`: NoTone} {
		if got := parse(t, `{"style":`+js+`}`).Style; got != want {
			t.Errorf("style %s = %q", js, got)
		}
	}
	got := parse(t, `{"appStyles":{"com.a":"formal","com.b":null,"com.c":"bogus","":"short","com.d":3,"com.e":"translate"}}`).AppStyles
	if want := (map[string]Tone{"com.a": Formal, "com.b": NoTone}); !reflect.DeepEqual(got, want) {
		t.Errorf("appStyles = %v", got)
	}
	if s := parse(t, `{"style":"friendly"}`).With(Patch{"style": nil}); s.Style != NoTone {
		t.Errorf("null patch left style %q", s.Style)
	}
}

func TestPatchKeepsTheRest(t *testing.T) {
	base := parse(t, `{"language":"vi","accessibilityEverGranted":true,"appStyles":{"com.b":null},"provider":"claudeCli"}`)
	got := base.With(Patch{"model": "m", "bogus": 1})
	want := base
	want.Model = "m"
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestEditSeesTheCurrentSettings(t *testing.T) {
	s := Open(t.TempDir())
	for _, w := range []string{" Xpiki ", "xpiki", "", "K8s"} {
		if _, _, err := s.Edit(func(c Settings) Patch { return Patch{"dictionary": append([]string{w}, c.Dictionary...)} }); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(s.Get().Dictionary, ","); got != "K8s,xpiki" {
		t.Errorf("dictionary = %s", got)
	}
}

func TestHotkeyLabel(t *testing.T) {
	if got := Default().Hotkey.Label(); got != "⌥⌘G" {
		t.Error(got)
	}
}
