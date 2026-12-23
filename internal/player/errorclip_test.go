package player

import (
	"testing"

	"stremio-cliuwu/internal/store"
)

func TestIsErrorClip(t *testing.T) {
	ep := &PlayRequest{MediaType: "series"}
	lib := &PlayRequest{MediaType: "other"}
	for _, c := range []struct {
		req  *PlayRequest
		dur  float64
		want bool
	}{
		{ep, 8, true}, {ep, 30, true}, {ep, 179.9, true},
		{ep, 180, false}, {ep, 1440, false}, {ep, 0, false},
		{lib, 30, false}, {nil, 30, false},
	} {
		if got := isErrorClip(c.req, c.dur); got != c.want {
			t.Errorf("%v s: got %v, want %v", c.dur, got, c.want)
		}
	}
}

func TestMarkErrorClipDropsQueueOnce(t *testing.T) {
	p := New(store.AppConfig{}, nil)
	req := PlayRequest{VideoID: "ep", Label: "ep", MediaType: "series", Entry: store.HistoryEntry{ID: "show", VideoID: "ep"}}
	p.now = &req
	p.state = State{Alive: true, Label: "ep", VideoID: "ep"}
	p.Queue(PlayRequest{VideoID: "next", Label: "next"})
	p.markErrorClip()
	if p.Queued() != nil || p.state.NextLabel != "" || !p.ended || !p.clip {
		t.Fatalf("queued=%v label=%q ended=%v clip=%v", p.Queued(), p.state.NextLabel, p.ended, p.clip)
	}
	// A second call must not reset anything a user does after the clip.
	p.Queue(PlayRequest{VideoID: "manual", Label: "manual"})
	p.markErrorClip()
	if p.Queued() == nil {
		t.Fatal("second markErrorClip dropped a new queue")
	}
}
