package player

import (
	"testing"

	"stremio-cliuwu/internal/store"
)

func TestKindCommand(t *testing.T) {
	cfg := store.AppConfig{
		MpvCmdMovie: "apply-profile movie",
		MpvCmdShow:  " apply-profile show\n",
		MpvCmdAnime: "script-binding anime-profile",
	}
	for _, c := range []struct {
		req  *PlayRequest
		want string
	}{
		{&PlayRequest{MediaType: "movie"}, "apply-profile movie"},
		{&PlayRequest{MediaType: "series"}, "apply-profile show"},
		{&PlayRequest{MediaType: "series", Entry: store.HistoryEntry{Source: "anime"}}, "script-binding anime-profile"},
		{&PlayRequest{MediaType: "movie", Entry: store.HistoryEntry{Source: "anime"}}, "script-binding anime-profile"},
		{&PlayRequest{MediaType: "other"}, ""},
		{nil, ""},
	} {
		if got := kindCommand(c.req, cfg); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.req, got, c.want)
		}
	}
	if got := kindCommand(&PlayRequest{MediaType: "movie"}, store.AppConfig{MpvCmdMovie: `{"command":["quit"]}`}); got != "" {
		t.Errorf("json line sent: %q", got)
	}
}

func TestTakeKindCommandOncePerWindow(t *testing.T) {
	p := New(store.AppConfig{MpvCmdShow: "apply-profile show"}, nil)
	take := func() string {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.takeKindCommand()
	}
	req := &PlayRequest{MediaType: "series"}
	p.now = req
	p.state.Duration = 0
	p.restarted = true
	if got := take(); got != "" {
		t.Fatalf("before duration known = %q", got)
	}
	p.state.Duration = 1440
	if got := take(); got != "apply-profile show" {
		t.Fatalf("first = %q", got)
	}
	if got := take(); got != "" {
		t.Fatalf("second in same window = %q", got)
	}
	p.kindSent = false
	if got := take(); got != "apply-profile show" {
		t.Fatalf("new window = %q", got)
	}
	p.kindSent = false
	p.replacing = true
	if got := take(); got != "" {
		t.Fatalf("while replacing = %q", got)
	}
}
