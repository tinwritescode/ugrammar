package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeClaude is a claude CLI made of a shell script, so the tests run the real process code.
func fakeClaude(t *testing.T, script string) *Engine {
	t.Helper()
	p := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Engine{&claudeCLI{path: p, model: "haiku", timeout: 10 * time.Second}}
}

const okReply = `echo '{"type":"result","is_error":false,"result":"<corrected>I have an apple.</corrected>"}'`

func TestClaudeCall(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OUT", dir)
	t.Setenv("ANTHROPIC_API_KEY", "bogus")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "bogus")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", "/kept")
	e := fakeClaude(t, `cat > "$OUT/stdin"; for a in "$@"; do echo "[$a]"; done > "$OUT/args"; env > "$OUT/env"; pwd -P > "$OUT/pwd"; `+okReply)
	r := Request{Text: "I has a apple.", Dictionary: []string{"Xpiki"}}
	if got, err := e.Check(t.Context(), r); err != nil || got.Corrected != "I have an apple." {
		t.Fatalf("%+v, %v", got, err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := read("stdin"); got != buildPrompt(r) {
		t.Errorf("stdin: %s", got)
	}
	hasAll(t, read("args"), "[-p]\n[--output-format]\n[json]\n[--model]\n[haiku]\n", "[--tools]\n[]\n", "[--setting-sources]\n[]\n")
	// An API key in the environment would win over the subscription sign-in.
	env := read("env")
	hasNone(t, env, "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDECODE")
	hasAll(t, env, "CLAUDE_CONFIG_DIR=/kept", "HOME=")
	if tmp, _ := filepath.EvalSymlinks(os.TempDir()); strings.TrimSpace(read("pwd")) != tmp {
		t.Errorf("ran in %s", read("pwd"))
	}
}

// Every failure shape seen from the real CLI (2.1.358).
func TestClaudeFailures(t *testing.T) {
	js := func(status, result string) string {
		return `cat >/dev/null; echo '{"type":"result","subtype":"success","is_error":true,"api_error_status":` + status + `,"result":"` + result + `"}'; exit 1`
	}
	for name, c := range map[string]struct {
		script, message string
		kind            Kind
	}{
		"signed out":    {js("null", "Not logged in · Please run /login"), "Not logged in · Please run /login", ClaudeLogin},
		"expired":       {js("401", "OAuth token expired"), "OAuth token expired", ClaudeLogin},
		"bad key":       {js("401", "Invalid API key · Fix external API key"), "", ClaudeLogin},
		"no such model": {js("404", "There is an issue with the selected model (haiku)."), "", ClaudeModel},
		"usage":         {js("429", "You have hit your session limit · resets 3pm"), "", ClaudeLimit},
		"usage as 403":  {js("403", "Your weekly limit was reached"), "", ClaudeLimit},
		"credit":        {js("400", "Credit balance is too low"), "", ClaudeLimit},
		"overloaded":    {js("529", "Overloaded"), "Overloaded", Process},
		// The CLI may refuse before reading stdin; the broken pipe must not hide why.
		"bad flag":  {`echo "boot" >&2; echo "error: unknown option" >&2; echo >&2; exit 1`, "claude CLI failed: error: unknown option", Process},
		"login err": {`echo "Please run /login" >&2; exit 1`, "claude CLI failed: Please run /login", ClaudeLogin},
		"silent":    {`cat >/dev/null`, "claude CLI failed: no result", Process},
		"empty":     {`cat >/dev/null; echo '{}'`, "claude CLI failed: no result", Process},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := fakeClaude(t, c.script).Check(t.Context(), Request{Text: strings.Repeat("long text ", 20_000)})
			if kindOf(err) != c.kind || (c.message != "" && err.Error() != c.message) {
				t.Errorf("%v (%s)", err, kindOf(err))
			}
			if e, ok := err.(*Error); ok && c.kind == ClaudeModel && e.Model != "haiku" {
				t.Errorf("model %q", e.Model)
			}
		})
	}
}

func TestClaudeMissing(t *testing.T) {
	e := &Engine{&claudeCLI{path: "/nope/claude", timeout: time.Second}}
	if _, err := e.Test(t.Context()); kindOf(err) != ClaudeMissing {
		t.Error(err)
	}
}

func TestClaudeOutputWithOtherLines(t *testing.T) {
	result := `{"type":"result","is_error":false,"result":"x"}`
	for _, out := range []string{
		result,
		"warning: update available\n" + result + "\n",
		`{"type":"system"}` + "\n" + result + "\nbye",
		`[{"type":"system"},` + result + `]`,
	} {
		if got, _, err := parseClaude([]byte(out), "", true); err != nil || got != "x" {
			t.Errorf("%s: %q, %v", out, got, err)
		}
	}
}

func TestClaudeTimeoutKillsTheWholeGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	t.Setenv("OUT", pidFile)
	e := fakeClaude(t, `sleep 60 & echo $! > "$OUT"; wait`)
	e.backend.(*claudeCLI).timeout = 700 * time.Millisecond
	start := time.Now()
	if _, err := e.Test(t.Context()); kindOf(err) != ClaudeTimeout || err.Error() != "Timed out after 0.7s" {
		t.Error(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %v", took)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	for range 50 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("child %d outlived the timeout", pid)
}

func TestResolveClaude(t *testing.T) {
	const home = "/Users/u"
	have := func(paths ...string) func(string) bool {
		return func(p string) bool { return slices.Contains(paths, p) }
	}
	for _, c := range []struct {
		setting, path string
		runnable      func(string) bool
		want          string
	}{
		{"/x/claude", "", have(), "/x/claude"},
		{"~/bin/claude", "", have(), "/Users/u/bin/claude"},
		{"", "/a:.:/b", have("claude", "/b/claude"), "/b/claude"},
		{"", "/a", have("/Users/u/.local/bin/claude", "/opt/homebrew/bin/claude"), "/Users/u/.local/bin/claude"},
		{"", "/a", have("/usr/local/bin/claude"), "/usr/local/bin/claude"},
		{"", "/a", have(), "claude"},
	} {
		if got := resolveClaude(c.setting, home, c.path, c.runnable); got != c.want {
			t.Errorf("%q on %q = %q, want %q", c.setting, c.path, got, c.want)
		}
	}
}

// Talks to the real CLI and spends a little of the plan: UGRAMMAR_LIVE_CLAUDE=1 go test -run Live ./internal/engine -v
func TestLiveClaude(t *testing.T) {
	if os.Getenv("UGRAMMAR_LIVE_CLAUDE") == "" {
		t.Skip("set UGRAMMAR_LIVE_CLAUDE=1 to run")
	}
	e := &Engine{&claudeCLI{model: "haiku", timeout: 60 * time.Second}}
	r, err := e.Check(t.Context(), Request{Text: "I has a apple.", Explain: true})
	t.Logf("%+v, %v", r, err)
	if err != nil || r.Corrected != "I have an apple." {
		t.Fail()
	}
}

// npm's claude is a script for the node beside it, and a GUI app's PATH does not reach that folder.
func TestClaudeFindsWhatItsInstallerPutBesideIt(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	e := fakeClaude(t, `cat >/dev/null; beside`)
	beside := filepath.Join(filepath.Dir(e.backend.(*claudeCLI).path), "beside")
	if err := os.WriteFile(beside, []byte("#!/bin/sh\n"+okReply), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Check(t.Context(), Request{Text: "I has a apple."}); err != nil {
		t.Error(err)
	}
}
