package ui

import (
	"testing"

	"stremio-cliuwu/internal/download"
	"stremio-cliuwu/internal/player"
	"stremio-cliuwu/internal/store"
	"stremio-cliuwu/internal/stremio"

	tea "github.com/charmbracelet/bubbletea"
)

func busyKind(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, isStreams := cmd().(streamsMsg)
	_, isCatalog := cmd().(catalogPageMsg)
	_, isSearch := cmd().(searchMsg)
	_, isSeason := cmd().(seriesMetaMsg)
	_, isEpisodes := cmd().(episodesMsg)
	return !(isStreams || isCatalog || isSearch || isSeason || isEpisodes)
}

func TestScreensWaitForAddonsBeforeFetching(t *testing.T) {
	old := ctx
	t.Cleanup(func() { ctx = old })
	ctx = &appCtx{loading: true}

	stream := newStreamScreen(streamTarget{VideoID: "tt1", MediaType: "movie"})
	before := stream.id
	if cmd := stream.Init(); !busyKind(cmd) { // never returns a streamsMsg
		t.Fatal("stream fetch ran before addons were ready")
	}
	if stream.id != before || stream.loaded {
		t.Fatalf("stream screen started fetching: id changed=%v loaded=%v", stream.id != before, stream.loaded)
	}
	if stream.addonsReady() == nil {
		t.Fatal("stream screen did not start loading once addons were ready")
	}

	cat := newCatalogScreen(stremio.CatalogRef{ID: "c"})
	if cmd := cat.Init(); !busyKind(cmd) {
		t.Fatal("catalog fetch ran before addons were ready")
	}
	if cat.addonsReady() == nil {
		t.Fatal("catalog screen skipped loading once addons were ready")
	}

	search := newSearchScreen("test")
	if cmd := search.Init(); !busyKind(cmd) {
		t.Fatal("search ran before addons were ready")
	}
	if search.addonsReady() == nil {
		t.Fatal("search screen did not start loading once addons were ready")
	}

	ctx = &appCtx{loading: false}
	season := newSeasonScreen(stremio.Meta{ID: "tt2", Type: "series"}, -1)
	ctx.loading = true
	if cmd := season.Init(); !busyKind(cmd) {
		t.Fatal("season fetch ran before addons were ready")
	}
	if season.addonsReady() == nil {
		t.Fatal("season screen did not start loading once addons were ready")
	}
}

func TestMenuShowsLoadingUntilAddonsReady(t *testing.T) {
	old := ctx
	t.Cleanup(func() { ctx = old })
	ctx = &appCtx{loading: true, refs: stremio.AddonList{}}
	ctx.player = player.New(store.AppConfig{}, nil)
	ctx.downloader = download.New()

	m := newMenuScreen()
	if got := m.View(); got != "\n\n  "+stSub.Render("loading addons…") {
		t.Fatalf("menu view while loading = %q", got)
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}}); cmd != nil {
		t.Fatal("menu accepted a key while addons were still loading")
	}
	ctx.setAddons([]stremio.Addon{{TransportURL: "u", Manifest: stremio.Manifest{Name: "A"}}})
	ctx.loading = false
	m.rebuild()
	if got := m.View(); got == "" || got == "\n\n  "+stSub.Render("loading addons…") {
		t.Fatal("menu stayed on the loading view after addons were ready")
	}
}
