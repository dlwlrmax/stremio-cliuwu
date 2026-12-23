package stremio

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"stremio-cliuwu/internal/jsonio"
	"stremio-cliuwu/internal/paths"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Addons are now plain manifest URLs kept in addons.json. No account, no
// authKey, no vault — you paste the same URLs you'd paste into Stremio:
//
//	https://v3-cinemeta.strem.io/manifest.json
//	https://torrentio.strem.fun/torbox=<key>/manifest.json
//
// Anything the old GetAddons() call returned was just this list anyway.

const defaultCinemeta = "https://v3-cinemeta.strem.io/manifest.json"
const defaultKitsu = "https://anime-kitsu.strem.fun/manifest.json"

// The official subtitles addon. Seeded because subtitles are the one thing
// you'd otherwise have to know to go looking for — a missing stream is
// obvious immediately, a missing subtitle only becomes obvious mid-episode.
const defaultOpenSubtitles = "https://opensubtitles-v3.strem.io/manifest.json"

// ── Persistence ───────────────────────────────────────────────────────────────

func LoadAddonRefs() AddonList {
	var al AddonList
	if err := jsonio.Read(paths.AddonsFile(), &al); err != nil {
		return AddonList{}
	}
	return al
}

func SaveAddonRefs(al AddonList) error { return jsonio.Write(paths.AddonsFile(), al) }

// SeedAddons writes the two metadata addons every install needs. Called once
// when addons.json doesn't exist yet.
func SeedAddons() AddonList {
	al := AddonList{Items: []AddonRef{
		{URL: defaultCinemeta},
		{URL: defaultKitsu},
		{URL: defaultOpenSubtitles},
	}}
	SaveAddonRefs(al)
	return al
}

func AddAddonRef(raw string) (string, error) {
	u, err := NormalizeManifestURL(raw)
	if err != nil {
		return "", err
	}
	al := LoadAddonRefs()
	for _, it := range al.Items {
		if it.URL == u {
			return u, fmt.Errorf("already added")
		}
	}
	al.Items = append(al.Items, AddonRef{URL: u})
	return u, SaveAddonRefs(al)
}

func RemoveAddonRef(idx int) {
	al := LoadAddonRefs()
	if idx < 0 || idx >= len(al.Items) {
		return
	}
	al.Items = append(al.Items[:idx], al.Items[idx+1:]...)
	SaveAddonRefs(al)
}

func ToggleAddonRef(idx int) {
	al := LoadAddonRefs()
	if idx < 0 || idx >= len(al.Items) {
		return
	}
	al.Items[idx].Disabled = !al.Items[idx].Disabled
	SaveAddonRefs(al)
}

// MoveAddonRef shifts an entry by delta. Order matters: stream results are
// grouped in addon order, so this is how you put your debrid addon on top.
func MoveAddonRef(idx, delta int) int {
	al := LoadAddonRefs()
	j := idx + delta
	if idx < 0 || idx >= len(al.Items) || j < 0 || j >= len(al.Items) {
		return idx
	}
	al.Items[idx], al.Items[j] = al.Items[j], al.Items[idx]
	SaveAddonRefs(al)
	return j
}

// ── URL handling ──────────────────────────────────────────────────────────────

// NormalizeManifestURL accepts anything you'd realistically paste and turns it
// into a canonical https manifest URL.
func NormalizeManifestURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("empty url")
	}

	// Markdown link paste: [text](url)
	if strings.HasPrefix(s, "[") {
		if i := strings.Index(s, "("); i >= 0 && strings.HasSuffix(s, ")") {
			s = s[i+1 : len(s)-1]
		}
	}

	// stremio:// deep links are just https with a different scheme
	s = strings.TrimPrefix(s, "stremio://")
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}

	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("not a url: %v", err)
	}
	if u.Host == "" {
		return "", fmt.Errorf("no host in url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		u.Scheme = "https"
	}
	if !strings.HasSuffix(u.Path, "/manifest.json") {
		u.Path = strings.TrimRight(u.Path, "/") + "/manifest.json"
	}
	return u.String(), nil
}

// addonLabel is a never-empty display name. Some manifests omit `name`, and an
// empty string was silently collapsing section headers to blank lines.
func addonLabel(a Addon) string {
	if n := strings.TrimSpace(a.Manifest.Name); n != "" {
		return n
	}
	if u, err := url.Parse(a.TransportURL); err == nil && u.Host != "" {
		return u.Host
	}
	if a.Manifest.ID != "" {
		return a.Manifest.ID
	}
	return "addon"
}

// addonBase strips /manifest.json to get the resource root.
func addonBase(a Addon) string {
	return strings.TrimSuffix(strings.TrimRight(a.TransportURL, "/"), "/manifest.json")
}

// RedactURL hides credentials embedded in an addon path so the TUI and any
// logs don't casually leak a debrid key.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	segs := strings.Split(u.Path, "/")
	for i, seg := range segs {
		if j := strings.Index(seg, "="); j > 0 {
			key := seg[:j]
			segs[i] = key + "=" + maskSecret(seg[j+1:])
		} else if len(seg) > 24 && !strings.Contains(seg, ".") {
			// Long opaque segments are usually an encoded config blob.
			segs[i] = maskSecret(seg)
		}
	}
	u.Path = strings.Join(segs, "/")
	u.User = nil
	if u.RawQuery != "" {
		q := u.Query()
		for k, vs := range q {
			for i, v := range vs {
				vs[i] = maskSecret(v)
			}
			q[k] = vs
		}
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// maskSecret keeps just enough of a value to tell two keys apart. Short values
// are hidden entirely: showing most of a 6-character key is showing the key.
func maskSecret(v string) string {
	if len(v) <= 8 {
		return "…"
	}
	return v[:3] + "…" + v[len(v)-2:]
}

var urlInText = regexp.MustCompile(`https?://[^\s"']+`)

// RedactErr is err.Error() with any URL in it redacted. Go's http errors embed
// the full request URL, which for an addon is the one carrying the debrid key.
func RedactErr(err error) string {
	if err == nil {
		return ""
	}
	return urlInText.ReplaceAllStringFunc(err.Error(), RedactURL)
}

// ── Fetching ──────────────────────────────────────────────────────────────────

// manifestTimeout bounds a single manifest fetch. Startup waits on all of
// them, so the slowest one sets how long the app takes to be usable.
var manifestTimeout = 5 * time.Second

// manifestRetryTimeout is the second, patient attempt at a manifest that missed
// manifestTimeout. Nothing waits on it, so it can afford to be generous: a
// self-hosted aggregator such as AIOStreams validates its whole config on the
// first request after idling and routinely takes three to seven seconds.
var manifestRetryTimeout = 20 * time.Second

func FetchAddon(manifestURL string) Addon { return fetchAddon(manifestURL, manifestTimeout) }

func fetchAddon(manifestURL string, timeout time.Duration) Addon {
	a := Addon{TransportURL: manifestURL}
	if err := GetJSONTimeout(manifestURL, &a.Manifest, timeout); err != nil {
		a.Err = err
		return a
	}
	// Valid JSON that isn't a manifest, like an addon's {"error": ...} for a
	// bad key, would otherwise load as an addon that offers nothing.
	if m := a.Manifest; m.ID == "" && m.Name == "" && len(m.Resources) == 0 && len(m.Catalogs) == 0 {
		a.Err = errNotManifest
		return a
	}
	if a.Manifest.Name == "" {
		a.Manifest.Name = RedactURL(manifestURL)
	}
	return a
}

var errNotManifest = errors.New("not an addon manifest")

// unreachable is whether a manifest failed in a way that can pass: slow, down,
// rate limited or not reachable, rather than answering that the url or key is
// wrong.
func unreachable(err error) bool {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Code >= 500 || he.Code == 408 || he.Code == 429
	}
	return err != nil && !errors.Is(err, errNotManifest)
}

// LoadAddons fetches every enabled manifest concurrently, preserving the
// configured order. Failed addons come back with Err set rather than being
// dropped, so the addons screen can show you what's broken.
func LoadAddons(al AddonList) []Addon { return LoadAddonsWith(al, nil) }

// LoadAddonsWith is LoadAddons, using an addon's saved manifest when it can't
// be reached.
func LoadAddonsWith(al AddonList, saved map[string]Manifest) []Addon {
	var enabled []AddonRef
	for _, r := range al.Items {
		if !r.Disabled {
			enabled = append(enabled, r)
		}
	}
	out := make([]Addon, len(enabled))
	var wg sync.WaitGroup
	for i, r := range enabled {
		wg.Add(1)
		go func(i int, r AddonRef) {
			defer wg.Done()
			a := FetchAddon(r.URL)
			if m, ok := saved[r.URL]; ok && unreachable(a.Err) {
				a = Addon{TransportURL: r.URL, Manifest: m, Saved: true}
			}
			out[i] = a
		}(i, r)
	}
	wg.Wait()
	return out
}

// LoadAddonsCached is LoadAddons with a last-good manifest fallback saved on
// disk. A slow or rate-limited addon loads its previous manifest instead of
// staying broken for the whole session.
func LoadAddonsCached(al AddonList) []Addon {
	saved := map[string]Manifest{}
	if b, err := os.ReadFile(paths.ManifestsFile()); err == nil && json.Unmarshal(b, &saved) != nil {
		saved = map[string]Manifest{}
	}
	out := LoadAddonsWith(al, saved)

	keep := map[string]Manifest{}
	for _, r := range al.Items {
		if m, ok := saved[r.URL]; ok {
			keep[r.URL] = m
		}
	}
	for _, a := range out {
		if a.Err == nil && !a.Saved {
			keep[a.TransportURL] = a.Manifest
		}
	}
	old, _ := json.Marshal(saved)
	now, _ := json.Marshal(keep)
	if !bytes.Equal(old, now) {
		if b, err := json.Marshal(keep); err == nil {
			jsonio.WriteAtomic(paths.ManifestsFile(), b, 0600)
		}
	}
	return out
}

// RetryFailed fetches again, with the longer manifestRetryTimeout, every addon
// whose manifest failed, and reports whether any of them came back. The input
// is left alone, since it's the slice other goroutines are reading; healthy
// addons are copied across untouched.
func RetryFailed(in []Addon) ([]Addon, bool) {
	out := slices.Clone(in)
	var recovered atomic.Bool
	var wg sync.WaitGroup
	for i, a := range in {
		if a.Err == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if b := fetchAddon(a.TransportURL, manifestRetryTimeout); b.Err == nil {
				out[i] = b
				recovered.Store(true)
			}
		}()
	}
	wg.Wait()
	return out, recovered.Load()
}

// OKAddons filters out the ones that failed to load.
func OKAddons(in []Addon) []Addon {
	var out []Addon
	for _, a := range in {
		if a.Err == nil {
			out = append(out, a)
		}
	}
	return out
}
