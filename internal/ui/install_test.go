package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseChecksumSelectsAssetAndRejectsBadDigest(t *testing.T) {
	sum := sha256.Sum256([]byte("binary"))
	good := hex.EncodeToString(sum[:])
	bad := strings.Repeat("A", 64) // uppercase: not what we write
	sums := []byte(bad + "  stremio-cliuwu-linux-amd64\n" + good + " *stremio-cliuwu-linux-arm64\n")
	if got := releaseChecksum(sums, "stremio-cliuwu-linux-amd64"); got != "" {
		t.Fatalf("accepted uppercase digest %q", got)
	}
	if got := releaseChecksum(sums, "stremio-cliuwu-linux-arm64"); got != good {
		t.Fatalf("got %q, want %q", got, good)
	}
}

func TestSwapReleaseReplacesBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "app")
	next := filepath.Join(dir, "app.new")
	os.WriteFile(exe, []byte("old"), 0755)
	os.WriteFile(next, []byte("new"), 0755)
	oldWindows := releaseOnWindows
	releaseOnWindows = false
	defer func() { releaseOnWindows = oldWindows }()
	if err := swapRelease(next, exe); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(exe)
	if string(b) != "new" {
		t.Fatalf("got %q", b)
	}
}
