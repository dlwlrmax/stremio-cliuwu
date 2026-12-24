package store

import (
	"os"
	"path/filepath"
	"stremio-cliuwu/internal/paths"
	"strings"
	"testing"
	"time"
)

func TestSubPrefRoundTripAndOff(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	LoadSubPrefs()

	if _, ok := GetSubPref("show"); ok {
		t.Fatal("fresh store should be empty")
	}
	SetSubPref("show", "English", "plugin")
	if p, ok := GetSubPref("show"); !ok || p.Lang != "English" || p.Src != "plugin" {
		t.Errorf("got %+v %v", p, ok)
	}

	// "off" survives a reload from disk and is replaced by a hand pick.
	SetSubPref("show", SubOff, "")
	LoadSubPrefs()
	if p, ok := GetSubPref("show"); !ok || p.Lang != SubOff {
		t.Errorf("off not persisted: %+v %v", p, ok)
	}
	SetSubPref("show", "Spanish", "embedded")
	if p, _ := GetSubPref("show"); p.Lang != "Spanish" {
		t.Errorf("hand pick should replace off, got %+v", p)
	}

	DeleteSubPref("show")
	if _, ok := GetSubPref("show"); ok {
		t.Error("delete should forget the show")
	}
}

func TestAudioPrefRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	LoadAudioPrefs()

	if _, ok := GetAudioPref("show"); ok {
		t.Fatal("fresh store should be empty")
	}
	SetAudioPref("show", "", "x") // an untagged track is not a preference
	if _, ok := GetAudioPref("show"); ok {
		t.Fatal("empty language must not be stored")
	}
	SetAudioPref("show", "French", "Surround")
	LoadAudioPrefs()
	if p, ok := GetAudioPref("show"); !ok || p.Lang != "French" || p.Track != "Surround" {
		t.Errorf("not persisted: %+v %v", p, ok)
	}
	DeleteAudioPref("show")
	if _, ok := GetAudioPref("show"); ok {
		t.Error("delete should forget the show")
	}
}

func TestBingeKeepsOldGroupWhenNewIsEmpty(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	LoadBingePrefs()
	SetBinge("show", "grpA")
	SetBinge("show", "")
	if got := GetBinge("show"); got != "grpA" {
		t.Errorf("empty group must not clear the choice, got %q", got)
	}
}

// A recent row whose show is gone is skipped by recentEntries, so the screen's
// index no longer lines up with data.Recent. Clearing has to hit the right row.
func TestClearHistoryEntryMatchesByIdentity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	old := Hist
	t.Cleanup(func() { Hist = old })

	Hist = &HistoryStore{
		loaded:  true,
		pending: true, // keeps touch() from scheduling a background flush
		byVideo: map[string]EpRef{},
		data: HistoryFile{
			Version: HistoryVer,
			Shows: map[string]*ShowState{
				"keep": {Name: "Keep", Eps: map[string]*EpRecord{EpKey(1, 1): {}, EpKey(1, 2): {}}},
			},
			Recent: []RecentEntry{
				{ShowID: "orphan", Season: 1, Episode: 1}, // no matching show
				{ShowID: "keep", Season: 1, Episode: 1},
				{ShowID: "keep", Season: 1, Episode: 2},
			},
		},
	}

	items := Hist.recentEntries().Items
	if len(items) != 2 {
		t.Fatalf("orphan should be skipped, got %d items", len(items))
	}
	// items[0] is keep S1E1 but sits at data.Recent[1]; clearing "index 0"
	// the old way would have removed the orphan instead.
	ClearHistoryEntry(items[0])

	if _, ok := Hist.data.Shows["keep"].Eps[EpKey(1, 1)]; ok {
		t.Error("keep S1E1 state should be gone")
	}
	if _, ok := Hist.data.Shows["keep"].Eps[EpKey(1, 2)]; !ok {
		t.Error("keep S1E2 must survive")
	}
	if len(Hist.data.Recent) != 2 {
		t.Errorf("want 2 recent rows left, got %d", len(Hist.data.Recent))
	}
}

func TestEmbeddedPrefKeepsTrackAndSkipsNoChange(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	LoadSubPrefs()

	SetEmbeddedPref("show", "English", "Signs & Songs")
	LoadSubPrefs()
	p, ok := GetSubPref("show")
	if !ok || p.Lang != "English" || p.Src != "embedded" || p.Track != "Signs & Songs" {
		t.Fatalf("got %+v %v", p, ok)
	}

	// Saving the same thing again must not touch the file.
	fi1, _ := os.Stat(paths.SubsPrefsFile())
	time.Sleep(20 * time.Millisecond)
	SetEmbeddedPref("show", "English", "Signs & Songs")
	fi2, _ := os.Stat(paths.SubsPrefsFile())
	if !fi2.ModTime().Equal(fi1.ModTime()) {
		t.Error("identical preference was rewritten")
	}

	// A plain pick of the language clears the old track title.
	SetSubPref("show", "English", "plugin")
	if p, _ := GetSubPref("show"); p.Track != "" {
		t.Errorf("track title should not outlive the pick, got %+v", p)
	}
}

// An existing config, from before the setting, gets autoplay on; once it has
// been migrated, turning it off sticks.
func TestAutoPlayNextDefaultsOnAndStaysOff(t *testing.T) {
	old := AppConfig{Version: 15}
	if !old.SetDefaults() || !old.AutoPlayNext {
		t.Fatalf("migrated config: AutoPlayNext = %v, want true", old.AutoPlayNext)
	}
	old.AutoPlayNext = false
	if old.SetDefaults(); old.AutoPlayNext {
		t.Error("SetDefaults turned autoplay back on after the user turned it off")
	}
}

func TestMarkPositionFinalFlushesToDisk(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	old := Hist
	t.Cleanup(func() { Hist = old })
	Hist = &HistoryStore{}

	e := HistoryEntry{Name: "Film", ID: "tt1", Type: "movie", VideoID: "tt1"}
	AddHistory(e, 100)
	UpdatePosition("tt1", 42, 100)
	MarkPositionFinal("tt1")

	b, err := os.ReadFile(paths.HistFile())
	if err != nil {
		t.Fatalf("history not written: %v", err)
	}
	if !strings.Contains(string(b), `"p":42`) {
		t.Fatalf("final position missing from disk: %s", b)
	}
}

func TestLoadConfigBackfillsForkDefaultsInUpstreamConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldCfg := CfgNow()
	t.Cleanup(func() { PublishCfg(oldCfg) })

	p := paths.CfgFile()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	// Shaped like a config written by upstream v0.6.9.6: same version 17,
	// upstream field names, none of the fork-only fields.
	raw := `{"version":17,"auto_next":true,"autoplay":false,"next_season":false,"retry_loads":false,"update_checks":true}`
	if err := os.WriteFile(p, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}

	c := LoadConfig()
	if !c.AutoPlayNext {
		t.Error("AutoPlayNext = false, want fork default true")
	}
	if !c.AutoSync || !c.AutoSubtitle || c.AudioLang != "jpn,chi,eng" {
		t.Errorf("fork defaults not backfilled: sync=%v subtitle=%v audio=%q", c.AutoSync, c.AutoSubtitle, c.AudioLang)
	}
	saved, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"auto_play_next": true`, `"auto_sync": true`, `"auto_subtitle": true`, `"audio_lang": "jpn,chi,eng"`} {
		if !strings.Contains(string(saved), key) {
			t.Errorf("saved config missing %s:\n%s", key, saved)
		}
	}
}

func TestLoadConfigKeepsExplicitForkFalseValues(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldCfg := CfgNow()
	t.Cleanup(func() { PublishCfg(oldCfg) })

	p := paths.CfgFile()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	raw := `{"version":17,"auto_play_next":false,"auto_sync":false,"auto_subtitle":false,"audio_lang":""}`
	if err := os.WriteFile(p, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}

	c := LoadConfig()
	if c.AutoPlayNext || c.AutoSync || c.AutoSubtitle || c.AudioLang != "" {
		t.Errorf("explicit settings overwritten: %+v", c)
	}
}
