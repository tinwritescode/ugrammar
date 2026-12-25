// Package macos holds what the app asks of macOS through files and command-line tools: its bundle, starting at
// login, relaunching, and other apps' identifiers. Nothing here needs cgo or a window.
package macos

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/tinwritescode/ugrammar/internal/atomicfile"
)

// Info.plist keys.
const (
	BundleID      = "CFBundleIdentifier"
	BundleVersion = "CFBundleShortVersionString"
)

// BundleOf returns the .app that holds the executable, or "" when it runs outside one.
func BundleOf(exe string) string {
	contents, macOS := filepath.Split(filepath.Dir(exe))
	app := filepath.Dir(filepath.Clean(contents))
	if macOS != "MacOS" || filepath.Base(contents) != "Contents" || filepath.Ext(app) != ".app" {
		return ""
	}
	return app
}

// PlistValue reads one string of an app's Info.plist.
func PlistValue(ctx context.Context, app, key string) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", key, "raw", "-o", "-",
		filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		return "", fmt.Errorf("reading %s of %s: %w", key, filepath.Base(app), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Open opens a file or URL with its default app.
func Open(ctx context.Context, target string) error { return run(ctx, "/usr/bin/open", target) }

// Reveal shows a file in Finder.
func Reveal(ctx context.Context, path string) error { return run(ctx, "/usr/bin/open", "-R", path) }

// ResetAccessibility drops the app's Accessibility grant, so macOS asks again. A grant for an older signature
// looks switched on in System Settings yet does nothing; this is the way out.
func ResetAccessibility(ctx context.Context, bundleID string) error {
	return run(ctx, "/usr/bin/tccutil", "reset", "Accessibility", bundleID)
}

func run(ctx context.Context, name string, args ...string) error {
	if out, err := exec.CommandContext(ctx, name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(name), err, bytes.TrimSpace(out))
	}
	return nil
}

// Relaunch opens the app again once this process has exited. The caller quits.
func Relaunch(app string) error {
	cmd := exec.Command("/bin/sh", "-c", `while kill -0 "$1" 2>/dev/null; do sleep 0.1; done; exec /usr/bin/open "$2"`,
		"sh", strconv.Itoa(os.Getpid()), app)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // outlives this process
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// LoginItem is the LaunchAgent that starts the app at login. Name and contents match what earlier versions
// wrote, so there is never a second one.
type LoginItem struct {
	path, exe string
}

func NewLoginItem(home, exe string) LoginItem {
	return LoginItem{filepath.Join(home, "Library", "LaunchAgents", "ugrammar.plist"), exe}
}

func (l LoginItem) Enabled() bool {
	_, err := os.Stat(l.path)
	return err == nil
}

func (l LoginItem) Set(on bool) error {
	if !on {
		if err := os.Remove(l.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	var exe bytes.Buffer
	if err := xml.EscapeText(&exe, []byte(l.exe)); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return err
	}
	return atomicfile.Write(l.path, fmt.Appendf(nil, loginPlist, exe.String()))
}

const loginPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
  <dict>
    <key>Label</key>
    <string>ugrammar</string>
    <key>AssociatedBundleIdentifiers</key>
    <array/>
    <key>ProgramArguments</key>
    <array>
      <string>%s</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
  </dict>
</plist>
`
