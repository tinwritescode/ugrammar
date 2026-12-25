// ugrammar is a menu-bar app that fixes grammar in whatever app you are typing in.
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/tinwritescode/ugrammar/internal/app"
	"github.com/tinwritescode/ugrammar/internal/desktop"
	"github.com/tinwritescode/ugrammar/internal/helper"
	"github.com/tinwritescode/ugrammar/internal/macos"
	"github.com/tinwritescode/ugrammar/internal/update"
)

const (
	bundleID   = "dev.ugrammar.app"
	devVersion = "0.0.0-dev"
)

// version is set by scripts/package.ts.
var version = devVersion

//go:embed all:dist
var dist embed.FS

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ugrammar:", err)
		os.Exit(1)
	}
}

func run() error {
	pages, err := fs.Sub(dist, "dist")
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	// UGRAMMAR_DATA runs a second copy beside the installed app, with its own settings.
	id, dir := bundleID, os.Getenv("UGRAMMAR_DATA")
	if dir == "" {
		dir = app.DataDir(filepath.Join(home, "Library", "Application Support"))
	} else {
		id += ".other"
	}

	d := desktop.New(desktop.Options{ID: id, Pages: pages, Theme: os.Getenv("UGRAMMAR_THEME")})
	log := debugLog()
	log("start version=" + version)
	bundle := macos.BundleOf(exe)
	c := app.Config{
		Version: version, Dir: dir, Log: log, Shell: d,
		System: mac{exe, bundle, macos.NewLoginItem(home, exe)},
		Helper: func(events func(helper.Event)) helper.Transport {
			return helper.Start(d.Context(), helperPath(exe), events)
		},
	}
	if bundle != "" && version != devVersion {
		c.Updater = update.New(update.FeedURL, update.Key(), version, bundle)
	}
	return d.Run(app.New(d.Context(), c))
}

// helperPath is beside the program, or where swift builds it when run from the repository.
func helperPath(exe string) string {
	const name = "grammar-helper"
	if p := filepath.Join(filepath.Dir(exe), name); isFile(p) {
		return p
	}
	return filepath.Join("helper", ".build", "release", name)
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// debugLog writes to /tmp/proofy-debug.log when PROOFY_DEBUG is set: how things went, never any text.
func debugLog() func(string) {
	if _, on := os.LookupEnv("PROOFY_DEBUG"); !on {
		return func(string) {}
	}
	f, err := os.OpenFile("/tmp/proofy-debug.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return func(string) {}
	}
	return func(line string) {
		fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), line) // one write per line
	}
}

// mac is the app's own bundle and the macOS tools it uses.
type mac struct {
	exe, bundle string
	macos.LoginItem
}

var _ app.System = mac{}

func (mac) Open(target string) error { return macos.Open(context.Background(), target) }
func (mac) Reveal(path string) error { return macos.Reveal(context.Background(), path) }

// ResetAccessibility goes by the id this very bundle has: a test copy must not reset the installed app.
func (m mac) ResetAccessibility() error {
	if m.bundle == "" {
		return errors.New("not running from an app bundle")
	}
	id, err := m.AppID(m.bundle)
	if err != nil {
		return err
	}
	return macos.ResetAccessibility(context.Background(), id)
}

func (mac) AppID(path string) (string, error) {
	return macos.PlistValue(context.Background(), path, macos.BundleID)
}

func (m mac) AppPath() string {
	if m.bundle != "" {
		return m.bundle
	}
	return m.exe
}

func (m mac) LaunchAtLogin() bool            { return m.Enabled() }
func (m mac) SetLaunchAtLogin(on bool) error { return m.Set(on) }
func (m mac) Relaunch() error                { return macos.Relaunch(m.AppPath()) }
