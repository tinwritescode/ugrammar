package macos

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundleOf(t *testing.T) {
	for exe, want := range map[string]string{
		"/Applications/ugrammar.app/Contents/MacOS/ugrammar": "/Applications/ugrammar.app",
		"/tmp/ugrammar":            "",
		"/tmp/Contents/MacOS/x":    "",
		"/tmp/a.app/Contents/x":    "",
		"/a.app/Resources/MacOS/x": "",
	} {
		if got := BundleOf(exe); got != want {
			t.Errorf("BundleOf(%q) = %q, want %q", exe, got, want)
		}
	}
}

func TestLoginItem(t *testing.T) {
	home := t.TempDir()
	exe := "/Applications/a & b.app/Contents/MacOS/ugrammar"
	l := NewLoginItem(home, exe)
	if l.Enabled() || l.Set(false) != nil {
		t.Fatal("a missing item should be off, and turning it off a no-op")
	}
	if err := l.Set(true); err != nil || !l.Enabled() {
		t.Fatal("not enabled", err)
	}
	path := filepath.Join(home, "Library/LaunchAgents/ugrammar.plist")
	out, err := exec.Command("/usr/bin/plutil", "-extract", "ProgramArguments.0", "raw", "-o", "-", path).Output()
	if err != nil || strings.TrimSpace(string(out)) != exe {
		t.Errorf("program = %q, %v", out, err)
	}
	if err := l.Set(false); err != nil || l.Enabled() {
		t.Error("still enabled", err)
	}
}

func TestPlistValue(t *testing.T) {
	id, err := PlistValue(context.Background(), "/System/Applications/TextEdit.app", BundleID)
	if err != nil || id != "com.apple.TextEdit" {
		t.Error(id, err)
	}
	if _, err := PlistValue(context.Background(), t.TempDir(), BundleID); err == nil {
		t.Error("a folder without Info.plist has no identifier")
	}
}

func TestRunReportsTheToolsMessage(t *testing.T) {
	err := Open(context.Background(), filepath.Join(os.TempDir(), "does-not-exist-ugrammar"))
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Error(err)
	}
}
