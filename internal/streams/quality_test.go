package streams

import (
	"stremio-cliuwu/internal/stremio"
	"testing"
)

func TestPreferredQualityPriorityList(t *testing.T) {
	names := []string{"Other 720p", "Other 1080p", "Kitsune 720p", "Kitsune 1080p"}
	var in []stremio.Stream
	for _, n := range names {
		in = append(in, stremio.Stream{Name: n, URL: "u"})
	}
	got := Sort(in, "kitsune, 1080p", "", false)
	want := []string{"Kitsune 1080p", "Kitsune 720p", "Other 1080p", "Other 720p"}
	for i, w := range want {
		if got[i].Name != w {
			t.Fatalf("position %d = %q, want %q (all %v)", i, got[i].Name, w, got)
		}
	}
}

func TestBlockedMatchesPastEmojiAndSmallCaps(t *testing.T) {
	if !Blocked(stremio.Stream{Name: "Show.ᴄᴀᴍ.x264"}, []string{"cam"}) {
		t.Error("small caps cam should be blocked")
	}
	if Blocked(stremio.Stream{Name: "Show.Camelot.x264"}, []string{"cam"}) {
		t.Error("Camelot should not be blocked")
	}
	if !Blocked(stremio.Stream{Name: "Movie.🎬1080p.Upscaled"}, []string{"upscale*"}) {
		t.Error("emoji-separated word should match")
	}
}

func TestPreferredQualitiesSkipEmoji(t *testing.T) {
	in := []stremio.Stream{
		{Name: "Other.1080p", URL: "u"},
		{Name: "Movie.🎬1080p HDR", URL: "u"},
	}
	got := Sort(in, `"1080p HDR"`, "", false)
	if got[0].Name != "Movie.🎬1080p HDR" {
		t.Fatalf("quoted phrase should win past emoji: %v", got)
	}
}
