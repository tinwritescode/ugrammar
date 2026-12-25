// Package update finds newer releases, and replaces the installed app with one only once its signature, code
// signature, identity and version all check out.
package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"
	"golang.org/x/sys/unix"

	"github.com/tinwritescode/ugrammar/internal/macos"
	"github.com/tinwritescode/ugrammar/internal/minisign"
)

const (
	feedTimeout     = 30 * time.Second
	downloadTimeout = 15 * time.Minute
	maxFeed         = 1 << 20
	maxArchive      = 300 << 20
	maxUnpacked     = 1 << 30
	stagingPrefix   = ".ugrammar-update-"
)

// FeedURL is where every installed copy looks, so it can never change.
const FeedURL = "https://github.com/tinwritescode/ugrammar/releases/latest/download/latest.json"

// publicKey is in every installed copy too. Its secret half signs releases; see cmd/sign-update.
const publicKey = "dW50cnVzdGVkIGNvbW1lbnQ6IG1pbmlzaWduIHB1YmxpYyBrZXk6IENCQkVBNzEzNEJCNEQzQzAKUldUQTA3UkxFNmUreXdheVd5ZVUveUtDcnBPK1VpNm13VFR5OVJBa21pdjJOZ25uTFczcE8zRU4K"

// Key is what every release must be signed with.
func Key() minisign.PublicKey {
	k, err := minisign.ParsePublicKey(publicKey)
	if err != nil {
		panic(err) // a constant, and tested
	}
	return k
}

// Feed is the release feed, latest.json. Its shape is fixed: installed copies read it.
type Feed struct {
	Version   string              `json:"version"`
	PubDate   string              `json:"pub_date"`
	Platforms map[string]Artifact `json:"platforms"`
}

type Artifact struct {
	Signature string `json:"signature"`
	URL       string `json:"url"`
}

// Platform is this machine's key in the feed.
func Platform() string {
	arch := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH]
	return runtime.GOOS + "-" + arch
}

// Release is a version newer than the running one.
type Release struct {
	Version  string
	artifact Artifact
}

type Client struct {
	feed    string
	key     minisign.PublicKey
	current string
	bundle  string
	http    *http.Client
	// inspect checks the unpacked app; tests replace it, since they have no signed app.
	inspect func(ctx context.Context, app string, r Release) error
}

// New returns a client for the app at bundle, which runs version current.
func New(feed string, key minisign.PublicKey, current, bundle string) *Client {
	c := &Client{feed: feed, key: key, current: current, bundle: bundle, http: &http.Client{}}
	c.inspect = c.inspectApp
	return c
}

func canonical(v string) string { return "v" + strings.TrimPrefix(v, "v") }

// Check returns the newest release, or nil when the app is up to date.
func (c *Client) Check(ctx context.Context) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, feedTimeout)
	defer cancel()
	b, err := c.get(ctx, c.feed, maxFeed)
	if err != nil {
		return nil, fmt.Errorf("update feed: %w", err)
	}
	var f Feed
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("update feed: %w", err)
	}
	if !semver.IsValid(canonical(f.Version)) {
		return nil, fmt.Errorf("update feed: bad version %q", f.Version)
	}
	if semver.Compare(canonical(f.Version), canonical(c.current)) <= 0 {
		return nil, nil
	}
	a, ok := f.Platforms[Platform()]
	if !ok {
		return nil, fmt.Errorf("update feed: no build for %s", Platform())
	}
	return &Release{strings.TrimPrefix(f.Version, "v"), a}, nil
}

// Install puts the release in the app's place. The running process keeps the old one until it restarts.
// On any error the installed app is as it was.
func (c *Client) Install(ctx context.Context, r Release) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	archive, err := c.get(ctx, r.artifact.URL, maxArchive)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	if err := c.key.Verify(archive, r.artifact.Signature); err != nil {
		return err
	}

	// Next to the app, so that the swap stays on one volume.
	parent := filepath.Dir(c.bundle)
	if old, err := filepath.Glob(filepath.Join(parent, stagingPrefix+"*")); err == nil {
		for _, dir := range old {
			_ = os.RemoveAll(dir) // left by a crash
		}
	}
	staging, err := os.MkdirTemp(parent, stagingPrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := unpack(archive, staging); err != nil {
		return fmt.Errorf("unpack: %w", err)
	}
	fresh := filepath.Join(staging, "ugrammar.app") // whatever the user calls the installed one
	if err := c.inspect(ctx, fresh, r); err != nil {
		return err
	}
	// One atomic exchange: at no moment is there no app, or half of one.
	if err := unix.RenamexNp(fresh, c.bundle, unix.RENAME_SWAP); err != nil {
		return fmt.Errorf("swap: %w", err)
	}
	return nil
}

func (c *Client) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("too large")
	}
	return b, nil
}

// unpack writes a .tar.gz into dir. An app bundle needs only folders and files; anything else is refused, and
// os.Root keeps every path inside dir.
func unpack(archive []byte, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return err
	}
	tr := tar.NewReader(io.LimitReader(gz, maxUnpacked))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(h.Name)
		switch h.Typeflag {
		case tar.TypeXGlobalHeader:
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				return err
			}
			if err := writeFile(root, name, tr, os.FileMode(h.Mode)&0o755|0o600); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unexpected entry %q", h.Name)
		}
	}
}

func writeFile(root *os.Root, name string, r io.Reader, mode os.FileMode) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}

// inspectApp refuses an app whose code signature is broken, that is another app, or that is not the version
// the feed promised (an old signed release offered again as a new one).
func (c *Client) inspectApp(ctx context.Context, app string, r Release) error {
	if out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", app).CombinedOutput(); err != nil {
		return fmt.Errorf("codesign: %w: %s", err, bytes.TrimSpace(out))
	}
	id, err := macos.PlistValue(ctx, c.bundle, macos.BundleID)
	if err != nil {
		return err
	}
	for key, want := range map[string]string{macos.BundleID: id, macos.BundleVersion: r.Version} {
		got, err := macos.PlistValue(ctx, app, key)
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("the update's %s is %q, not %q", key, got, want)
		}
	}
	return nil
}
