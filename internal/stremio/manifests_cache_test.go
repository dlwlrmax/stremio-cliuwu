package stremio

import (
	"net/http"
	"net/http/httptest"
	"os"
	"stremio-cliuwu/internal/paths"
	"sync/atomic"
	"testing"
	"time"
)

func TestLoadAddonsWithFallsBackToSavedManifest(t *testing.T) {
	old := manifestTimeout
	manifestTimeout = 40 * time.Millisecond
	t.Cleanup(func() { manifestTimeout = old })

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
	}))
	defer slow.Close()

	al := AddonList{Items: []AddonRef{{URL: slow.URL + "/manifest.json"}}}
	saved := map[string]Manifest{slow.URL + "/manifest.json": {ID: "saved", Name: "Saved Addon"}}
	got := LoadAddonsWith(al, saved)
	if len(got) != 1 || got[0].Err != nil || !got[0].Saved || got[0].Manifest.Name != "Saved Addon" {
		t.Fatalf("saved fallback not used: %+v", got)
	}
}

func TestLoadAddonsCachedSavesAndReusesManifest(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`{"id":"a","name":"Alpha","resources":["stream"],"types":["movie"]}`))
	}))
	defer srv.Close()

	al := AddonList{Items: []AddonRef{{URL: srv.URL + "/manifest.json"}}}
	first := LoadAddonsCached(al)
	if len(first) != 1 || first[0].Err != nil || first[0].Saved {
		t.Fatalf("first load: %+v", first)
	}
	if _, err := os.Stat(paths.ManifestsFile()); err != nil {
		t.Fatalf("manifest cache not written: %v", err)
	}

	down.Store(true)
	second := LoadAddonsCached(al)
	if len(second) != 1 || second[0].Err != nil || !second[0].Saved || second[0].Manifest.Name != "Alpha" {
		t.Fatalf("cached fallback: %+v", second)
	}
}
