// Package ipc is what crosses between the Go side and the web UI. src/shared/bindings.ts is generated from
// these types by TestTypeScriptBindings.
//
// JSON rules the generator relies on: a field with omitempty is optional in TypeScript, and a field tagged
// `ts:"nullable"` may be null. Slices are sent as [], never null.
package ipc

import (
	"github.com/tinwritescode/ugrammar/internal/diff"
	"github.com/tinwritescode/ugrammar/internal/history"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

type PopoverKind string

const (
	Diff    PopoverKind = "diff"
	Message PopoverKind = "message"
	Loading PopoverKind = "loading"
	// Note is a reaction to the selection: text to read, closed by the user.
	Note PopoverKind = "note"
)

type PopoverPayload struct {
	Kind      PopoverKind `json:"kind"`
	Original  string      `json:"original,omitempty"`
	Corrected string      `json:"corrected,omitempty"`
	Ops       []diff.Op   `json:"ops,omitempty"`
	Message   string      `json:"message,omitempty"`
	AppName   string      `json:"appName,omitempty"`
	Notes     []string    `json:"notes,omitempty"`
	// Esc dismisses it; auto-check popups leave Esc to the app being typed in.
	Esc bool `json:"esc"`
	// UI language, set when it is shown.
	Lang i18n.Lang `json:"lang"`
}

func DiffPayload(original, corrected, appName string, notes []string) PopoverPayload {
	return PopoverPayload{
		Kind: Diff, Original: original, Corrected: corrected, Ops: diff.Words(original, corrected),
		AppName: appName, Notes: notes,
	}
}

// AppInfo is an excluded app as the tray lists it; no name or icon when it is not installed.
type AppInfo struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Icon string `json:"icon,omitempty"` // base64 PNG
}

type Choice string

const (
	Accept  Choice = "accept"
	Dismiss Choice = "dismiss"
	// Later: closed without a decision (timed out, or another popover took its place).
	Later Choice = "later"
)

type StatusKind string

const (
	Idle            StatusKind = "idle"
	Checking        StatusKind = "checking"
	Paused          StatusKind = "paused"
	Failed          StatusKind = "error"
	NeedsPermission StatusKind = "needs_permission"
)

// PermissionID names a macOS permission. Only Accessibility is used today.
type PermissionID string

const Accessibility PermissionID = "accessibility"

type PermissionStatus struct {
	ID      PermissionID `json:"id"`
	Granted bool         `json:"granted"`
	// Asked: macOS has shown its own prompt, so the next step is the switch in System Settings.
	Asked bool `json:"asked"`
	// Was granted before but macOS no longer trusts this build (common after a rebuild or re-sign). System
	// Settings still lists the app, so opening Settings alone will not fix it.
	Stale bool `json:"stale"`
}

// UpdateNote is how the last manual "check for updates" went, shown under its button until the tray closes.
type UpdateNote string

const (
	UpdateChecking    UpdateNote = "checking"
	UpdateDownloading UpdateNote = "downloading"
	UpToDate          UpdateNote = "up_to_date"
	UpdateFailed      UpdateNote = "failed"
	UpdateUnsupported UpdateNote = "unsupported"
)

type TrayState struct {
	Status   StatusKind        `json:"status"`
	Message  string            `json:"message,omitempty"`
	Settings settings.Settings `json:"settings"`
	Hotkey   string            `json:"hotkey"`
	Insights []history.Insight `json:"insights"`
	// Words checked and fixes applied, this week and last.
	Week      history.WeekSummary `json:"week"`
	HasAPIKey bool                `json:"hasApiKey"`
	// Version installed in place, waiting for a restart.
	Update     string     `json:"update,omitempty"`
	UpdateNote UpdateNote `json:"updateNote,omitempty"`
	// Auto-check fixes not acted on yet, oldest first.
	Pending     []PendingFix       `json:"pending"`
	Permissions []PermissionStatus `json:"permissions"`
	// Read from the macOS login item, not settings.json.
	LaunchAtLogin bool `json:"launchAtLogin"`
}

// PendingFix is an auto-check fix waiting in the menu-bar list.
type PendingFix struct {
	ID      int       `json:"id"`
	AppName string    `json:"appName,omitempty"`
	Ops     []diff.Op `json:"ops"`
	Notes   []string  `json:"notes"`
}

type ConnectionStatus struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// EngineDraft holds engine fields typed in the setup view, not saved yet.
type EngineDraft struct {
	// Settings keys; a blank value keeps the saved one.
	Settings settings.Patch `json:"settings"`
	APIKey   string         `json:"apiKey"`
}

// Events sent to the web UI.
const (
	EventPopoverShow     = "popover:show"
	EventTrayState       = "tray:state"
	EventOpenPermissions = "tray:open_permissions"
)
