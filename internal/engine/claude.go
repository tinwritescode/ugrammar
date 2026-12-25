package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// claudeMinTimeout: the CLI signs in and warms up on every call, so it never gets less than this.
const claudeMinTimeout = 30 * time.Second

// The instructions ride in the prompt, as for the HTTP engine; this only replaces Claude Code's coding-agent prompt.
const claudeSystemPrompt = "You are a text-processing function. Follow the instructions in the user's message exactly and write only the requested output."

// claudeCLI asks through the user's own Claude Code install: `claude -p --output-format json`, prompt on stdin.
type claudeCLI struct {
	path, model string
	timeout     time.Duration
}

// claudeArgs makes it a pure text call: no tools, MCP servers, user or project settings, hooks, slash
// commands or saved sessions.
func claudeArgs(model string) []string {
	return []string{
		"-p", "--output-format", "json", "--model", model, "--system-prompt", claudeSystemPrompt,
		"--tools", "", "--strict-mcp-config", "--setting-sources", "", "--disable-slash-commands", "--no-session-persistence",
	}
}

// Variables that would change who pays or how the CLI behaves. An API key or token wins over the
// subscription sign-in; the others make the CLI think it runs inside another Claude Code.
var dropEnv = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SSE_PORT"}

func claudeEnv(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(dropEnv, k)
	})
}

// resolveClaude is setting when set; else the first claude on PATH, then in the installers' usual places. A
// GUI app's PATH rarely includes ~/.local/bin, so the bare name is only the last resort.
func resolveClaude(setting, home, path string, runnable func(string) bool) string {
	if rest, ok := strings.CutPrefix(setting, "~/"); ok && home != "" {
		return filepath.Join(home, rest)
	}
	if setting != "" {
		return setting
	}
	var dirs []string
	for _, d := range filepath.SplitList(path) {
		if filepath.IsAbs(d) {
			dirs = append(dirs, d)
		}
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local/bin"), filepath.Join(home, ".claude/local"))
	}
	for _, d := range append(dirs, "/opt/homebrew/bin", "/usr/local/bin") {
		if p := filepath.Join(d, "claude"); runnable(p) {
			return p
		}
	}
	return "claude"
}

func isRunnable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}

func (c *claudeCLI) name() string { return "claude CLI, " + c.model }

func (c *claudeCLI) ask(parent context.Context, prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	// Looked up on every call: the CLI updates itself, and may be installed while the app runs.
	home, _ := os.UserHomeDir()
	program := resolveClaude(c.path, home, os.Getenv("PATH"), isRunnable)
	cmd := exec.CommandContext(ctx, program, claudeArgs(c.model)...)
	cmd.Env = claudeEnv(os.Environ())
	// Away from any project, so no CLAUDE.md or project settings are picked up.
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// Its own process group, so a timeout also ends whatever the CLI started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second

	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case parent.Err() != nil:
		return "", parent.Err()
	case ctx.Err() != nil:
		return "", &Error{Kind: ClaudeTimeout, Message: timedOut(c.timeout)}
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return "", &Error{Kind: ClaudeMissing, Message: "claude not found: " + program}
	case err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay):
		return "", &Error{Kind: Process, Message: "Could not run " + program + ": " + err.Error()}
	}
	reply, err := parseClaude(stdout.Bytes(), stderr.String(), err == nil)
	var e *Error
	if errors.As(err, &e) && e.Kind == ClaudeModel {
		e.Model = c.model
	}
	return reply, err
}

// parseClaude reads the model's text out of what the CLI printed. exitedOK is whether it exited with 0.
func parseClaude(stdout []byte, stderr string, exitedOK bool) (string, error) {
	r := findResult(stdout)
	reply, hasReply := r["result"].(string)
	failed, flagged := r["is_error"].(bool)
	status, _ := r["api_error_status"].(float64)
	switch {
	case hasReply && !failed && (flagged || exitedOK):
		return reply, nil
	case hasReply && reply != "":
		return "", &Error{Kind: classify(int(status), reply), Message: reply}
	}
	why := "no result"
	for line := range strings.Lines(stderr) {
		if l := strings.TrimSpace(line); l != "" {
			why = l
		}
	}
	return "", &Error{Kind: classify(int(status), why), Message: "claude CLI failed: " + why}
}

// findResult is the result object: the whole output, or, if the CLI printed other lines or events around
// it, the last one of type "result".
func findResult(stdout []byte) map[string]any {
	var whole any
	if json.Unmarshal(stdout, &whole) == nil {
		switch v := whole.(type) {
		case map[string]any:
			return v
		case []any:
			return lastResult(v)
		}
	}
	var lines []any
	for line := range bytes.Lines(stdout) {
		var v any
		if json.Unmarshal(line, &v) == nil {
			lines = append(lines, v)
		}
	}
	return lastResult(lines)
}

func lastResult(events []any) map[string]any {
	for _, e := range slices.Backward(events) {
		if m, ok := e.(map[string]any); ok && m["type"] == "result" {
			return m
		}
	}
	return nil
}

var (
	limitWords = regexp.MustCompile(`(?i)hit your .*limit|(usage|session|weekly|spend|rate) limit|credit balance`)
	loginWords = regexp.MustCompile(`(?i)not logged in|/login|invalid api key|oauth|authenticat`)
	modelWords = regexp.MustCompile(`(?i)selected model`)
)

// classify names a CLI failure from its HTTP status (0 if none) and message. The words win: they are what
// the CLI shows, and a spent plan can also come with a 403.
func classify(status int, msg string) Kind {
	switch {
	case limitWords.MatchString(msg):
		return ClaudeLimit
	case loginWords.MatchString(msg):
		return ClaudeLogin
	case modelWords.MatchString(msg):
		return ClaudeModel
	}
	switch status {
	case http.StatusTooManyRequests:
		return ClaudeLimit
	case http.StatusUnauthorized, http.StatusForbidden:
		return ClaudeLogin
	case http.StatusNotFound:
		return ClaudeModel
	}
	return Process
}
