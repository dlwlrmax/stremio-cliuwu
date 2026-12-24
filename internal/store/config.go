package store

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"stremio-cliuwu/internal/jsonio"
	"stremio-cliuwu/internal/paths"
	"sync/atomic"
)

func LoadConfig() AppConfig {
	var c AppConfig
	backfilled := false
	if b, err := os.ReadFile(paths.CfgFile()); err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			jsonio.Quarantine(paths.CfgFile())
		} else {
			var present map[string]json.RawMessage
			if json.Unmarshal(b, &present) == nil {
				backfilled = backfillForkDefaults(&c, present)
			}
		}
	}

	if c.SetDefaults() || backfilled {
		SaveConfig(c) // write the upgrade back so it only happens once
	}
	return c
}

// backfillForkDefaults fills fields this fork had added when reading a config
// written before they existed. Version numbers alone are not enough: an
// upstream config can carry the same version while lacking fork-only fields,
// and encoding/json leaves absent bools false instead of their on-by-default
// values. A field that is present, even as false or "", was a user choice.
func backfillForkDefaults(c *AppConfig, present map[string]json.RawMessage) bool {
	changed := false
	if _, ok := present["auto_subtitle"]; !ok {
		c.AutoSubtitle = true
		changed = true
	}
	if _, ok := present["auto_sync"]; !ok {
		c.AutoSync = true
		changed = true
	}
	if _, ok := present["auto_play_next"]; !ok {
		c.AutoPlayNext = true
		changed = true
	}
	if _, ok := present["audio_lang"]; !ok {
		c.AudioLang = "jpn,chi,eng"
		changed = true
	}
	return changed
}

// cfgSnap is the config as of the last save, for goroutines.
//
// The app's live config is edited in place on the UI goroutine, which is fine there but a
// data race for the poster fetchers, the download worker and the player's read
// loop. They read this copy instead; SaveConfig, which every edit ends with,
// refreshes it.
var cfgSnap atomic.Pointer[AppConfig]

func PublishCfg(c AppConfig) { cfgSnap.Store(&c) }

// CfgNow returns the last published config. Safe from any goroutine.
func CfgNow() AppConfig {
	if p := cfgSnap.Load(); p != nil {
		return *p
	}
	return AppConfig{}
}

func SaveConfig(c AppConfig) error {
	PublishCfg(c)
	return jsonio.Write(paths.CfgFile(), c)
}

// DetectMpv looks for an mpv binary in the usual places.
func DetectMpv() string {
	if p, err := exec.LookPath("mpv"); err == nil {
		return p
	}

	var candidates []string
	switch runtime.GOOS {
	case "windows":
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
			if base == "" {
				continue
			}
			candidates = append(candidates,
				filepath.Join(base, "mpv", "mpv.exe"),
				filepath.Join(base, "mpv.net", "mpvnet.exe"),
			)
		}
	case "darwin":
		candidates = []string{
			"/opt/homebrew/bin/mpv",
			"/usr/local/bin/mpv",
			"/Applications/mpv.app/Contents/MacOS/mpv",
		}
	default:
		candidates = []string{
			"/usr/bin/mpv",
			"/usr/local/bin/mpv",
			"/var/lib/flatpak/exports/bin/io.mpv.Mpv",
			filepath.Join(os.Getenv("HOME"), ".nix-profile/bin/mpv"),
			"/run/current-system/sw/bin/mpv",
		}
	}

	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c
		}
	}
	return ""
}
