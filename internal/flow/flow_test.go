package flow

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tinwritescode/ugrammar/internal/engine"
	"github.com/tinwritescode/ugrammar/internal/helper"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/popover"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

const (
	before = "I has a apple."
	after  = "I have an apple."
)

// fake records what a run did as "verb text" lines.
type fake struct {
	paused, quickFix bool
	lang             settings.Language
	sel              helper.Selection
	readErr          error
	engineErr        error
	reply            string
	answer           popover.Answer
	writeErr         error
	copyErr          error
	gate             chan struct{}
	reading          chan struct{}
	log              []string
}

func newFake() *fake {
	return &fake{
		sel:    helper.Selection{Text: before, Method: "ax", PID: 7, BundleID: "com.apple.Notes", AppName: "Notes"},
		reply:  after,
		answer: popover.Answer{Choice: ipc.Accept, Text: after},
	}
}

func (f *fake) did(s ...string) { f.log = append(f.log, strings.TrimSpace(strings.Join(s, " "))) }

func (f *fake) Settings() settings.Settings {
	s := settings.Default()
	s.Paused, s.QuickFix, s.Language = f.paused, f.quickFix, f.lang
	return s
}

func (f *fake) ReadSelection(excluded []string) (helper.Selection, error) {
	if !slices.Contains(excluded, "com.apple.Terminal") {
		f.did("excluded apps not passed on")
	}
	if f.gate != nil {
		close(f.reading)
		<-f.gate
	}
	return f.sel, f.readErr
}

func (f *fake) WriteSelection(text string, s helper.Selection) error {
	if f.writeErr == nil {
		f.did("write", text)
	}
	return f.writeErr
}

func (f *fake) CopyText(text string) error {
	if f.copyErr == nil {
		f.did("copy", text)
	}
	return f.copyErr
}

func (f *fake) Check(_ context.Context, text string, tone settings.Tone, app string) (engine.Result, error) {
	f.did("check", app, string(tone))
	return engine.Result{Original: text, Corrected: f.reply}, f.engineErr
}

func (f *fake) React(context.Context, string) (string, error) {
	f.did("react")
	return f.reply, f.engineErr
}

func (f *fake) SetStatus(k ipc.StatusKind, m string) { f.did("status", string(k)) }
func (f *fake) Rest()                                { f.did("rest") }
func (f *fake) Notify(m string)                      { f.did("notify", m) }
func (f *fake) ShowLoading()                         { f.did("loading") }
func (f *fake) HideLoading()                         { f.did("hide") }
func (f *fake) ShowMessage(m string)                 { f.did("message", m) }
func (f *fake) ShowReaction(r string)                { f.did("reaction", r) }
func (f *fake) Applied(_, c string, _ []string)      { f.did("applied", c) }
func (f *fake) AccessibilityLost()                   { f.did("ax lost") }

func (f *fake) ShowDiff(p ipc.PopoverPayload) popover.Answer {
	f.did("diff", p.Corrected)
	return f.answer
}

// Every way a run can go, as the whole list of what it did.
func TestRun(t *testing.T) {
	en := i18n.For(i18n.EN)
	begin := []string{"status checking", "loading"}
	checked := append(slices.Clone(begin), "check com.apple.Notes")
	focusLost := en.FocusChanged
	for name, c := range map[string]struct {
		set  func(*fake)
		tone settings.Tone
		want Outcome
		log  []string
	}{
		"accept": {func(*fake) {}, "", Applied,
			append(slices.Clone(checked), "rest", "diff "+after, "write "+after, "applied "+after)},
		"accept some": {func(f *fake) { f.answer.Text = "I have a apple." }, "", Applied,
			append(slices.Clone(checked), "rest", "diff "+after, "write I have a apple.", "applied I have a apple.")},
		"dismiss": {func(f *fake) { f.answer = popover.Answer{Choice: ipc.Dismiss} }, "", Dismissed,
			append(slices.Clone(checked), "rest", "diff "+after)},
		"quick fix": {func(f *fake) { f.quickFix = true }, "", Applied,
			append(slices.Clone(checked), "rest", "write "+after, "applied "+after, "message "+en.Applied)},
		"a tone shows the diff even with quick fix": {func(f *fake) { f.quickFix = true }, settings.Formal, Applied,
			append(slices.Clone(begin), "check com.apple.Notes formal", "rest", "diff "+after, "write "+after, "applied "+after)},
		"a translation is not an insight": {func(*fake) {}, settings.Translate, Applied,
			append(slices.Clone(begin), "check com.apple.Notes translate", "rest", "diff "+after, "write "+after)},
		"nothing to fix": {func(f *fake) { f.reply = before }, "", Unchanged,
			append(slices.Clone(checked), "rest", "message "+en.NoErrors)},
		"paused": {func(f *fake) { f.paused = true }, "", Paused, nil},
		"too short": {func(f *fake) { f.sel.Text = "Hi there" }, "", TooShort,
			append(slices.Clone(begin), "message "+en.TooShort, "rest")},
		"nothing selected": {func(f *fake) { f.readErr = helper.NoSelection }, "", NoSelection,
			append(slices.Clone(begin), "message "+en.SelectFirst, "rest")},
		"password field": {func(f *fake) { f.readErr = helper.SecureField }, "", Skipped,
			append(slices.Clone(begin), "message Skipped: password or secure field.", "rest")},
		"in Vietnamese": {func(f *fake) { f.readErr, f.lang = helper.SecureField, "vi" }, "", Skipped,
			append(slices.Clone(begin), "message Bỏ qua: ô mật khẩu hoặc ô bảo mật.", "rest")},
		"no permission": {func(f *fake) { f.readErr = helper.NotTrusted }, "", NeedsPermission,
			append(slices.Clone(begin), "hide", "status needs_permission", "ax lost")},
		"engine error": {func(f *fake) { f.engineErr = &engine.Error{Kind: engine.Timeout, Message: "Timed out after 10s"} }, "", Failed,
			append(slices.Clone(checked), "hide", "status error", "notify "+i18n.Fill(en.CheckFailed, "msg", "Timed out after 10s"))},
		"signed out of Claude": {func(f *fake) { f.engineErr = &engine.Error{Kind: engine.ClaudeLogin, Message: "raw"} }, "", Failed,
			append(slices.Clone(checked), "hide", "status error", "notify "+i18n.Fill(en.CheckFailed, "msg", en.ClaudeLogin))},
		"write fails": {func(f *fake) { f.writeErr = helper.FocusChanged }, "", WriteFailed,
			append(slices.Clone(checked), "rest", "diff "+after, "copy "+after, "notify "+focusLost+" "+en.FixOnClipboard)},
		"quick write fails": {func(f *fake) { f.quickFix, f.writeErr = true, helper.FocusChanged }, "", WriteFailed,
			append(slices.Clone(checked), "rest", "hide", "copy "+after, "notify "+focusLost+" "+en.FixOnClipboard)},
		"write fails, for something was just copied": {func(f *fake) { f.writeErr = helper.ClipboardChanged }, "", WriteFailed,
			append(slices.Clone(checked), "rest", "diff "+after, "notify "+i18n.Fill(en.WriteFailed, "code", "clipboard_changed"))},
		"write and copy fail": {func(f *fake) { f.writeErr, f.copyErr = helper.FocusChanged, errors.New("boom") }, "", WriteFailed,
			append(slices.Clone(checked), "rest", "diff "+after, "notify "+focusLost)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			c.set(f)
			fl := New()
			if o := fl.Run(t.Context(), f, c.tone); o != c.want {
				t.Errorf("outcome %s, want %s", o, c.want)
			}
			if !slices.Equal(f.log, c.log) {
				t.Errorf("did:\n  %s\nwant:\n  %s", strings.Join(f.log, "\n  "), strings.Join(c.log, "\n  "))
			}
			if len(fl.slot) != 0 {
				t.Error("the run never let go")
			}
		})
	}
}

func TestReactShowsAndNeverWrites(t *testing.T) {
	f := newFake()
	f.reply = "Blunt"
	if o := New().React(t.Context(), f); o != Reacted {
		t.Error(o)
	}
	if want := []string{"status checking", "loading", "react", "rest", "reaction Blunt"}; !slices.Equal(f.log, want) {
		t.Errorf("did %q", f.log)
	}
	f = newFake()
	f.engineErr = errors.New("x")
	if o := New().React(t.Context(), f); o != Failed || slices.Contains(f.log, "rest") {
		t.Error(o, f.log)
	}
}

func TestSecondPressWhileBusyIsIgnored(t *testing.T) {
	f := newFake()
	f.gate, f.reading = make(chan struct{}), make(chan struct{})
	f.readErr = helper.NoSelection
	fl := New()
	first := make(chan Outcome)
	go func() { first <- fl.Run(t.Context(), f, "") }()
	<-f.reading
	second := newFake()
	if o := fl.Run(t.Context(), second, ""); o != Busy || len(second.log) != 0 {
		t.Error(o, second.log)
	}
	close(f.gate)
	if o := <-first; o != NoSelection {
		t.Error(o)
	}
}
