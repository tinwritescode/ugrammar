// Package engine fixes text with a language model: an OpenAI-compatible endpoint, or the user's Claude
// subscription through the claude CLI.
package engine

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"time"

	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

// Kind says what went wrong, so the app can tell the user what to do about it.
type Kind string

const (
	Timeout     Kind = "timeout"
	Network     Kind = "network"
	HTTP        Kind = "http"
	BadResponse Kind = "bad_response"
	// The claude CLI failed in a way not listed below.
	Process Kind = "process"
	// The CLI is not installed where the app looks.
	ClaudeMissing Kind = "claude_missing"
	// Not signed in, or the sign-in expired.
	ClaudeLogin Kind = "claude_login"
	// The plan's usage is spent.
	ClaudeLimit Kind = "claude_limit"
	// The account has no such model.
	ClaudeModel Kind = "claude_model"
	// No answer in time. The CLI keeps retrying silently when offline.
	ClaudeTimeout Kind = "claude_timeout"
)

// Error is every failure an Engine returns, except a cancelled context.
type Error struct {
	Kind    Kind
	Message string // in English, as the server or CLI put it
	Model   string // only with ClaudeModel
}

func (e *Error) Error() string { return e.Message }

// Explain is err for the user: what to do when the app knows, else the raw message.
func Explain(err error, s *i18n.Strings) string {
	var e *Error
	if !errors.As(err, &e) {
		return err.Error()
	}
	switch e.Kind {
	case ClaudeMissing:
		return s.ClaudeMissing
	case ClaudeLogin:
		return s.ClaudeLogin
	case ClaudeLimit:
		return i18n.Fill(s.ClaudeLimit, "msg", e.Message)
	case ClaudeModel:
		return i18n.Fill(s.ClaudeModel, "model", e.Model)
	case ClaudeTimeout:
		return i18n.Fill(s.ClaudeTimeout, "msg", e.Message)
	default:
		return e.Message
	}
}

// Purpose is why a check runs: background checks wait longer, for slow gateways.
type Purpose int

const (
	Hotkey Purpose = iota
	Background
)

// Background checks never time out sooner than this.
const backgroundMinTimeout = 30 * time.Second

// Setup is everything that decides a check's answer. Equal setups answer a sentence the same way, so
// cached answers stay valid.
type Setup struct {
	provider    settings.Provider
	endpoint    string // OpenAI only
	claudePath  string // Claude only
	model       string
	dictionary  []string
	explain     bool
	explainLang string
	style       settings.Tone
	appStyles   map[string]settings.Tone
}

func NewSetup(s settings.Settings) Setup {
	u := Setup{
		provider: s.Provider, dictionary: s.Dictionary, explain: s.Explain,
		explainLang: s.ExplainLang, style: s.Style, appStyles: s.AppStyles,
	}
	if s.Provider == settings.ClaudeCLI {
		u.claudePath, u.model = s.ClaudePath, s.ClaudeModel
	} else {
		u.endpoint, u.model = s.Endpoint, s.Model
	}
	return u
}

func (u Setup) Equal(o Setup) bool { return reflect.DeepEqual(u, o) }

// Request builds the check for text. An explicit tone (the rewrite menu) wins over the writing style, which
// is app's own (a bundle id, "" if unknown) or else the saved one.
func (u Setup) Request(text string, tone settings.Tone, app string) Request {
	style, own := u.appStyles[app]
	if !own {
		style = u.style
	}
	r := Request{Text: text, Dictionary: u.dictionary, Explain: u.explain, ExplainLang: u.explainLang, Tone: tone}
	if tone == settings.NoTone && style != settings.NoTone {
		r.Tone, r.ToneIsStyle = style, true
	}
	return r
}

// Engine makes an engine for this setup. timeout is the user's setting; apiKey is only used by the
// OpenAI-compatible engine.
func (u Setup) Engine(timeout time.Duration, purpose Purpose, apiKey string) *Engine {
	if purpose == Background {
		timeout = max(timeout, backgroundMinTimeout)
	}
	if u.provider == settings.ClaudeCLI {
		return &Engine{&claudeCLI{path: u.claudePath, model: u.model, timeout: max(timeout, claudeMinTimeout)}}
	}
	return &Engine{&openAI{endpoint: u.endpoint, model: u.model, apiKey: apiKey, timeout: timeout}}
}

// Usage is what one call spent, as far as the backend says.
type Usage struct {
	Model         string // what really answered, when it is not just the name asked for
	Input, Output int    // tokens
	USD           float64
}

// backend sends one prompt and returns the model's raw reply.
type backend interface {
	ask(ctx context.Context, prompt string) (string, Usage, error)
	// name is how the settings screen confirms a working connection.
	name() string
}

type Engine struct{ backend backend }

func (e *Engine) Check(ctx context.Context, r Request) (Result, error) {
	res, _, err := e.Measure(ctx, r)
	return res, err
}

// Measure is Check, and what it spent.
func (e *Engine) Measure(ctx context.Context, r Request) (Result, Usage, error) {
	raw, usage, err := e.backend.ask(ctx, buildPrompt(r))
	if err != nil {
		return Result{}, usage, err
	}
	res, err := finish(r, raw)
	return res, usage, err
}

// Ask sends prompt as it is. The app never does; the eval's judge does.
func (e *Engine) Ask(ctx context.Context, prompt string) (string, Usage, error) {
	return e.backend.ask(ctx, prompt)
}

// React describes how text reads to its receiver, in lang.
func (e *Engine) React(ctx context.Context, text, lang string) (string, error) {
	raw, _, err := e.backend.ask(ctx, reactionPrompt(text, lang))
	if err != nil {
		return "", err
	}
	return parseReaction(raw)
}

// Test makes a real call and names what answered.
func (e *Engine) Test(ctx context.Context) (string, error) {
	if _, _, err := e.backend.ask(ctx, pingPrompt); err != nil {
		return "", err
	}
	return fmt.Sprintf("Connected (%s)", e.backend.name()), nil
}

func timedOut(d time.Duration) string {
	return "Timed out after " + strconv.FormatFloat(d.Seconds(), 'g', -1, 64) + "s"
}
