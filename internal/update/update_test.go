package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinwritescode/ugrammar/internal/minisign"
)

type entry struct {
	name, body string
	kind       byte
	mode       int64
}

func archive(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		if e.kind == 0 {
			e.kind = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: e.mode, Size: int64(len(e.body))}
		if e.kind == tar.TypeSymlink {
			h.Linkname, h.Size = e.body, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// site serves a feed for one archive, and an app at 1.0.0 to update.
type site struct {
	*Client
	feed    Feed
	archive []byte
	bundle  string
}

func newSite(t *testing.T, version string, archive []byte) *site {
	t.Helper()
	key := minisign.Generate()
	s := &site{archive: archive, bundle: filepath.Join(t.TempDir(), "ugrammar 2.app")}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(s.feed) })
	mux.HandleFunc("/app", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(s.archive) })
	s.feed = Feed{Version: version, Platforms: map[string]Artifact{
		Platform(): {Signature: key.Sign(archive, "file:ugrammar.app.tar.gz"), URL: srv.URL + "/app"},
	}}
	s.Client = New(srv.URL+"/latest.json", key.Public(), "1.0.0", s.bundle)
	s.inspect = func(context.Context, string, Release) error { return nil }
	if err := os.MkdirAll(s.bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.bundle, "v"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *site) install(t *testing.T) error {
	t.Helper()
	r, err := s.Check(context.Background())
	if err != nil || r == nil {
		t.Fatalf("no update: %v %v", r, err)
	}
	return s.Install(context.Background(), *r)
}

// installed is what the app holds now, once nothing else is left beside it.
func (s *site) installed(t *testing.T) string {
	t.Helper()
	if left, _ := os.ReadDir(filepath.Dir(s.bundle)); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
	b, err := os.ReadFile(filepath.Join(s.bundle, "v"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestKeyParses(t *testing.T) { Key() }

func TestCheckComparesVersions(t *testing.T) {
	for version, newer := range map[string]bool{"0.9.9": false, "1.0.0": false, "1.0.1": true, "v1.10.0": true, "1.0.0-beta": false} {
		r, err := newSite(t, version, nil).Check(context.Background())
		if err != nil || (r != nil) != newer {
			t.Errorf("%s: %v, %v", version, r, err)
		}
	}
	if _, err := newSite(t, "soon", nil).Check(context.Background()); err == nil {
		t.Error("accepted a bad version")
	}
	s := newSite(t, "2.0.0", nil)
	s.feed.Platforms = nil
	if _, err := s.Check(context.Background()); err == nil {
		t.Error("a release without a build for this machine should be an error")
	}
}

func TestInstallReplacesTheApp(t *testing.T) {
	s := newSite(t, "1.1.0", archive(t,
		entry{name: "ugrammar.app/", kind: tar.TypeDir, mode: 0o755},
		entry{name: "ugrammar.app/v", body: "new", mode: 0o644},
		entry{name: "ugrammar.app/Contents/MacOS/ugrammar", body: "bin", mode: 0o755}))
	stale := filepath.Join(filepath.Dir(s.bundle), stagingPrefix+"1")
	if err := os.Mkdir(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.install(t); err != nil {
		t.Fatal(err)
	}
	if got := s.installed(t); got != "new" {
		t.Error("installed", got)
	}
	info, err := os.Stat(filepath.Join(s.bundle, "Contents/MacOS/ugrammar"))
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Error("the program is not executable", err)
	}
}

func TestABadUpdateLeavesTheAppAlone(t *testing.T) {
	good := archive(t, entry{name: "ugrammar.app/v", body: "new", mode: 0o644})
	for name, c := range map[string]struct {
		archive []byte
		change  func(*site)
	}{
		"changed archive": {good, func(s *site) { s.archive = append(bytes.Clone(good), 0) }},
		"rejected app": {good, func(s *site) {
			s.inspect = func(context.Context, string, Release) error { return errors.New("no") }
		}},
		"no app inside": {archive(t, entry{name: "other/v", body: "x", mode: 0o644}), nil},
		"escapes":       {archive(t, entry{name: "../v", body: "x", mode: 0o644}), nil},
		"link": {archive(t, entry{name: "ugrammar.app/v", body: "new", mode: 0o644},
			entry{name: "ugrammar.app/l", body: "/etc", kind: tar.TypeSymlink}), nil},
		"not an archive": {[]byte("hello"), nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, "1.1.0", c.archive)
			if c.change != nil {
				c.change(s)
			}
			if s.install(t) == nil {
				t.Error("installed")
			}
			if got := s.installed(t); got != "old" {
				t.Error("installed", got)
			}
		})
	}
}

// The real inspection, on a small ad-hoc signed app.
func TestInspectApp(t *testing.T) {
	app := func(id, version string) string {
		dir := filepath.Join(t.TempDir(), "ugrammar.app")
		if err := os.MkdirAll(filepath.Join(dir, "Contents/MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		plist := strings.NewReplacer("ID", id, "VERSION", version).Replace(`<?xml version="1.0"?><plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>x</string><key>CFBundleIdentifier</key><string>ID</string>
<key>CFBundleShortVersionString</key><string>VERSION</string></dict></plist>`)
		bin, err := os.ReadFile("/usr/bin/true")
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(os.WriteFile(filepath.Join(dir, "Contents/Info.plist"), []byte(plist), 0o600),
			os.WriteFile(filepath.Join(dir, "Contents/MacOS/x"), bin, 0o700)); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("/usr/bin/codesign", "-f", "-s", "-", dir).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return dir
	}
	c := New("", minisign.PublicKey{}, "1.0.0", app("a.b", "1.0.0"))
	check := func(dir string) error { return c.inspect(context.Background(), dir, Release{Version: "1.1.0"}) }
	if err := check(app("a.b", "1.1.0")); err != nil {
		t.Error(err)
	}
	if check(app("a.b", "0.9.0")) == nil {
		t.Error("accepted another version")
	}
	if check(app("a.c", "1.1.0")) == nil {
		t.Error("accepted another app")
	}
	broken := app("a.b", "1.1.0")
	if err := os.WriteFile(filepath.Join(broken, "Contents/extra"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if check(broken) == nil {
		t.Error("accepted a broken signature")
	}
}
