package store

import (
	"os"
	"stremio-cliuwu/internal/paths"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAutoSyncProgressMarksAndPushes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldHist := Hist
	oldCfg := CfgNow()
	oldFn := syncAccountFunc
	t.Cleanup(func() {
		Hist = oldHist
		PublishCfg(oldCfg)
		syncAccountFunc = oldFn
		ClearAccount()
	})

	// pending stops touch from spawning the debounce goroutine; this test flushes explicitly.
	Hist = &HistoryStore{pending: true}
	cfg := AppConfig{}
	cfg.SetDefaults()
	cfg.AutoSync = true
	PublishCfg(cfg)
	if err := SaveAccount(accountInfo{AuthKey: "test-key", Email: "a@example.test"}); err != nil {
		t.Fatal(err)
	}

	called := 0
	gotKey := ""
	syncAccountFunc = func(authKey string) (int, int, error) {
		called++
		gotKey = authKey
		return 0, 0, nil
	}

	AddHistory(HistoryEntry{Name: "Film", ID: "tt1", Type: "movie", VideoID: "tt1"}, 100)
	UpdatePosition("tt1", 42, 100)

	Hist.mu.Lock()
	ref := Hist.byVideo["tt1"]
	e := Hist.ep(ref.showID, ref.key)
	e.M = 1
	Hist.mu.Unlock()

	AutoSyncProgress("tt1")

	if called != 1 || gotKey != "test-key" {
		t.Fatalf("sync calls = %d key %q, want 1 test-key", called, gotKey)
	}
	Hist.mu.Lock()
	m := e.M
	Hist.mu.Unlock()
	if m <= 1 {
		t.Fatalf("sync clock M = %d, want advanced by AutoSyncProgress", m)
	}
	b, err := os.ReadFile(paths.HistFile())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"p":42`) {
		t.Fatalf("position not flushed to disk: %s", b)
	}
}

func TestAutoSyncProgressSkipsWithoutAccount(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldCfg := CfgNow()
	t.Cleanup(func() { PublishCfg(oldCfg) })
	cfg := AppConfig{}
	cfg.SetDefaults()
	cfg.AutoSync = true
	PublishCfg(cfg)

	oldFn := syncAccountFunc
	called := false
	syncAccountFunc = func(string) (int, int, error) { called = true; return 0, 0, nil }
	t.Cleanup(func() { syncAccountFunc = oldFn })

	AutoSyncProgress("tt1")
	if called {
		t.Fatal("synced without a signed-in account")
	}
}

func TestAutoSyncPushWaitsForRunningSync(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldCfg := CfgNow()
	oldFn := syncAccountFunc
	t.Cleanup(func() {
		PublishCfg(oldCfg)
		syncAccountFunc = oldFn
		ClearAccount()
	})
	cfg := AppConfig{}
	cfg.SetDefaults()
	cfg.AutoSync = true
	PublishCfg(cfg)
	if err := SaveAccount(accountInfo{AuthKey: "k"}); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	syncAccountFunc = func(string) (int, int, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return 0, 0, nil
	}

	go AutoSyncPush()
	<-started
	done := make(chan struct{})
	go func() {
		AutoSyncPush()
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("second push returned while the first was still running")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("second push did not run after the first finished")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("sync calls = %d, want 2", got)
	}
}
