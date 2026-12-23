package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"stremio-cliuwu/internal/stremio"
)

var (
	releaseDownloadBase       = "https://github.com/ilovealienz/stremio-cliuwu/releases/download/"
	releaseExecutable         = os.Executable
	releaseRename             = os.Rename
	releaseOnWindows          = runtime.GOOS == "windows"
	releaseMaxBinary    int64 = 64 << 20
)

// releaseAssetName is the release file built for this OS and CPU.
func releaseAssetName() string {
	name := "stremio-cliuwu-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// updateManagedBy names what installed the binary at path, when that's
// something other than a release download, which then owns its updates.
func updateManagedBy(path string) string {
	p := filepath.ToSlash(path)
	l := strings.ToLower(p)
	switch {
	case strings.HasPrefix(p, "/nix/store/"):
		return "Nix"
	case strings.Contains(p, "/Cellar/") || strings.Contains(p, "/homebrew/") || strings.Contains(p, "/linuxbrew/"):
		return "Homebrew"
	case strings.Contains(l, "/scoop/apps/"):
		return "Scoop"
	case strings.Contains(l, "/microsoft/winget/packages/"):
		return "winget"
	case strings.HasPrefix(p, "/usr/bin/") || strings.HasPrefix(p, "/usr/sbin/") || strings.HasPrefix(p, "/bin/"):
		return "your package manager"
	}
	return ""
}

type updateRelease struct {
	TagName string `json:"tag_name"`
	Draft   bool   `json:"draft"`
	Assets  []struct {
		Name   string `json:"name"`
		Digest string `json:"digest"` // "sha256:<hex>"; absent on older releases
	} `json:"assets"`
}

// InstallUpdate replaces the running binary with the latest release when
// it's newer, and returns that release's tag. The current process carries on;
// the new binary is used from the next start.
func InstallUpdate(say func(string)) (string, error) {
	exe, err := releaseExecutable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	if by := updateManagedBy(exe); by != "" {
		return "", fmt.Errorf("installed by %s; update it there", by)
	}

	var rel updateRelease
	if err := stremio.GetJSONTimeout(releasesURL, &rel, 15*time.Second); err != nil {
		return "", fmt.Errorf("couldn't ask GitHub for the latest release: %w", err)
	}
	if rel.TagName == "" || rel.Draft {
		return "", errors.New("GitHub didn't name a latest release")
	}
	switch compareVersions(version, rel.TagName) {
	case updateCurrent:
		return rel.TagName, errUpdateUpToDate
	case updateAhead:
		return "", fmt.Errorf("this build (%s) is newer than the latest release (%s)", version, rel.TagName)
	case updateUnknown:
		return "", errors.New("a dev build can't update itself; use the install script")
	}

	asset, digest := releaseAssetName(), ""
	found := false
	for _, a := range rel.Assets {
		if a.Name == asset {
			found, digest = true, strings.TrimPrefix(a.Digest, "sha256:")
		}
	}
	if !found {
		return "", fmt.Errorf("%s has no %s", rel.TagName, asset)
	}

	base := releaseDownloadBase + rel.TagName + "/"
	sums, err := releaseFetch(base+"checksums.txt", 1<<16)
	if err != nil {
		return "", fmt.Errorf("couldn't download checksums.txt: %w", err)
	}
	want := releaseChecksum(sums, asset)
	if want == "" {
		return "", fmt.Errorf("checksums.txt has no entry for %s", asset)
	}
	if digest != "" && digest != want {
		return "", fmt.Errorf("checksums.txt and GitHub disagree about %s", asset)
	}

	// Next to the binary, so the swap is a rename on one filesystem.
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".stremio-cliuwu.new-*")
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return "", fmt.Errorf("can't write to %s (%v)", dir, err)
	}
	defer os.Remove(tmp.Name()) // harmless once renamed
	err = releaseDownload(base+asset, tmp, want, say)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	mode := os.FileMode(0755)
	if fi, err := os.Stat(exe); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return "", err
	}
	if err := swapRelease(tmp.Name(), exe); err != nil {
		return "", err
	}
	return rel.TagName, nil
}

var errUpdateUpToDate = errors.New("already up to date")

func isUpdateUpToDate(err error) bool { return errors.Is(err, errUpdateUpToDate) }

// swapRelease moves next over exe. Windows can't replace a running exe but
// can rename it, so it goes to exe.old first and is deleted on the next start.
func swapRelease(next, exe string) error {
	if !releaseOnWindows {
		return releaseRename(next, exe)
	}
	old := exe + ".old"
	os.Remove(old)
	if err := releaseRename(exe, old); err != nil {
		return fmt.Errorf("couldn't move %s aside: %w", exe, err)
	}
	if err := releaseRename(next, exe); err != nil {
		releaseRename(old, exe)
		return err
	}
	return nil
}

func removeOldBinary() {
	if !releaseOnWindows {
		return
	}
	if exe, err := releaseExecutable(); err == nil {
		os.Remove(exe + ".old")
	}
}

func releaseChecksum(sums []byte, asset string) string {
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && (f[1] == asset || f[1] == "*"+asset) && isSHA256Hex(f[0]) {
			return f[0]
		}
	}
	return ""
}

func isSHA256Hex(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && s == strings.ToLower(s)
}

func cleanReleaseErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// releaseGet uses the app transport without its 15s whole-request limit,
// which a 9 MB download on a slow line would hit.
func releaseGet(u string) (*http.Response, context.CancelFunc, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	r, err := (&http.Client{Transport: stremio.HTTPClient.Transport}).Do(req)
	if err != nil {
		cancel()
		return nil, nil, cleanReleaseErr(err)
	}
	if r.StatusCode != http.StatusOK {
		r.Body.Close()
		cancel()
		return nil, nil, &stremio.HTTPError{Code: r.StatusCode}
	}
	return r, cancel, nil
}

func releaseFetch(u string, limit int64) ([]byte, error) {
	r, cancel, err := releaseGet(u)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("too big")
	}
	return b, err
}

// releaseDownload writes u to w, hashing as it goes so nothing is held in
// memory.
func releaseDownload(u string, w io.Writer, want string, say func(string)) error {
	r, cancel, err := releaseGet(u)
	if err != nil {
		return fmt.Errorf("couldn't download %s: %w", releaseFileName(u), err)
	}
	defer cancel()
	defer r.Body.Close()
	if say != nil {
		say("Downloading " + releaseFileName(u) + "...")
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(r.Body, releaseMaxBinary+1))
	if err != nil {
		return fmt.Errorf("download failed: %w", cleanReleaseErr(err))
	}
	if n > releaseMaxBinary {
		return errors.New("download is far bigger than a release should be")
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch for %s (expected %s, got %s)", releaseFileName(u), want, got)
	}
	if f, ok := w.(*os.File); ok {
		return f.Sync()
	}
	return nil
}

func releaseFileName(u string) string { return u[strings.LastIndex(u, "/")+1:] }
