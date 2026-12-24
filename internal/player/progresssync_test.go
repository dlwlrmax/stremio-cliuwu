package player

import (
	"testing"
	"time"

	"stremio-cliuwu/internal/store"
)

func TestOnPropertySchedulesPeriodicAccountSync(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldHist := store.Hist
	oldCfg := store.CfgNow()
	t.Cleanup(func() {
		store.Hist = oldHist
		store.PublishCfg(oldCfg)
	})
	store.Hist = &store.HistoryStore{}
	cfg := store.AppConfig{}
	cfg.SetDefaults()
	cfg.AutoSync = true
	store.PublishCfg(cfg)

	p := New(cfg, nil)
	p.now = &PlayRequest{VideoID: "tt1"}
	p.state = State{Duration: 3600, Pos: 10}
	p.lastSync = time.Now().Add(-progressSyncEvery - time.Second)

	p.onProperty("time-pos", float64(42))

	p.mu.Lock()
	gotPos := p.state.Pos
	gotSync := p.lastSync
	p.mu.Unlock()
	if gotPos != 42 {
		t.Fatalf("position = %v, want 42", gotPos)
	}
	if time.Since(gotSync) > time.Second {
		t.Fatalf("account sync clock not refreshed: %v ago", time.Since(gotSync))
	}
}

func TestOnPropertySkipsAccountSyncWhenOff(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldHist := store.Hist
	oldCfg := store.CfgNow()
	t.Cleanup(func() {
		store.Hist = oldHist
		store.PublishCfg(oldCfg)
	})
	store.Hist = &store.HistoryStore{}
	cfg := store.AppConfig{}
	cfg.SetDefaults()
	cfg.AutoSync = false
	store.PublishCfg(cfg)

	p := New(cfg, nil)
	p.now = &PlayRequest{VideoID: "tt1"}
	p.state = State{Duration: 3600, Pos: 10}
	old := time.Now().Add(-progressSyncEvery - time.Second)
	p.lastSync = old

	p.onProperty("time-pos", float64(42))

	p.mu.Lock()
	gotSync := p.lastSync
	p.mu.Unlock()
	if !gotSync.Equal(old) {
		t.Fatal("account sync clock moved with auto-sync off")
	}
}
