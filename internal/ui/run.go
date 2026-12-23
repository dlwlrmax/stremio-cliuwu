package ui

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"stremio-cliuwu/internal/download"
	"stremio-cliuwu/internal/paths"
	"stremio-cliuwu/internal/player"
	"stremio-cliuwu/internal/store"
	"stremio-cliuwu/internal/stremio"
	"stremio-cliuwu/internal/subsync"
	"strings"
	"sync"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
)

const appName = paths.AppName

// version is the build's version string, handed over by package main (which
// owns the -ldflags="-X main.version=…" hook). "dev" is what an untagged local
// build reports, which is more honest than a hardcoded number that goes stale.
var version = "dev"

// launchOpts is what the command line asked for.
type launchOpts struct {
	search bool   // open search
	first  bool   // …and jump into the first result
	kind   string // movie | show | anime, empty for any
	query  string
}

// parseArgs is hand-rolled rather than using the flag package so that
// "-sf -a chuunibyou" reads the way you'd expect, and so the query can be
// several words without quoting.
func parseArgs(args []string) (launchOpts, bool) {
	var o launchOpts
	var words []string

	for _, a := range args {
		switch a {
		case "--version", "-v":
			fmt.Printf("%s %s\n", appName, version)
			return o, false
		case "--update", "-u":
			if !selfUpdate() {
				os.Exit(1)
			}
			return o, false
		case "--config":
			fmt.Println(paths.ConfigDir())
			return o, false
		case "--help", "-h":
			usage()
			return o, false

		case "-s", "--search":
			o.search = true
		case "-sf", "--search-first":
			o.search, o.first = true, true
		case "-m", "--movies":
			o.kind = "movie"
		case "-t", "--shows":
			o.kind = "show"
		case "-a", "--anime":
			o.kind = "anime"

		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(os.Stderr, "unknown option %q\n\n", a)
				usage()
				return o, false
			}
			words = append(words, a)
		}
	}

	o.query = strings.Join(words, " ")
	return o, true
}

// startupCmd turns the parsed flags into the screen to open on launch.
func startupCmd(o launchOpts) tea.Cmd {
	label := map[string]string{"movie": "movies", "show": "shows", "anime": "anime"}

	switch {
	case o.query != "":
		return push(newSearchScreenWith(o.query, o.kind, o.first))
	case o.search:
		return push(searchPrompt())
	case o.kind != "":
		return browseKind(o.kind, label[o.kind])
	}
	return nil
}

// Run is the whole program: parse args, build the app, run the UI, clean up.
func Run(args []string, buildVersion string) {
	version = buildVersion
	removeOldBinary()
	opts, run := parseArgs(args)
	if !run {
		return
	}

	// Stop a second copy before it can share mpv or overwrite history.
	if err := store.LockInstance(); errors.Is(err, store.ErrRunning) {
		fmt.Fprintln(os.Stderr, appName+" is already running in another terminal")
		os.Exit(1)
	}
	defer store.UnlockInstance()

	cfg := store.LoadConfig()
	applyAccent(cfg.Accent)
	if cfg.MpvPath == "" {
		// Only worth writing once something was found; otherwise every launch
		// without mpv rewrites the config for nothing.
		if cfg.MpvPath = store.DetectMpv(); cfg.MpvPath != "" {
			store.SaveConfig(cfg)
		}
	}

	// First run: no addons.json yet, so seed the two metadata addons. Stream
	// addons are the user's to add — there's no account to pull them from.
	refs := stremio.LoadAddonRefs()
	store.LoadSubPrefs()
	store.LoadAudioPrefs()
	store.LoadBingePrefs()
	firstRun := false
	if len(refs.Items) == 0 {
		if _, err := os.Stat(paths.AddonsFile()); os.IsNotExist(err) {
			refs = stremio.SeedAddons()
			firstRun = true
		}
	}

	store.PublishCfg(cfg)
	// The addon list is replaced wholesale on reload, so the player asks for it
	// each time instead of holding a slice. ctx exists by the time it is called.
	pl := player.New(cfg, func() []stremio.Addon { return ctx.Addons() })
	downloader := download.New()
	ctx = &appCtx{
		cfg:        cfg,
		refs:       refs,
		player:     pl,
		downloader: downloader,
		loading:    true,
	}

	model := newApp(newMenuScreen())
	model.setStartup(func() tea.Cmd { return startupCmd(opts) })

	prog := tea.NewProgram(model, tea.WithAltScreen())
	ctx.prog = prog
	pl.Attach(prog)
	downloader.Attach(prog)

	// Manifests are fetched after the UI is up, not before it.
	//
	// LoadAddons waits for every one of them, and the http client allows
	// fifteen seconds — so a single unresponsive addon held the whole launch.
	// This is a background goroutine, which is what Send is for.
	//
	// The call has to sit inside the closure: arguments of a bare
	// `go f(g())` are evaluated by the caller, which would run LoadAddons on
	// this goroutine before the program ever started.
	go func() { prog.Send(addonsReadyMsg{Addons: stremio.LoadAddonsCached(refs)}) }()

	// Index only — no folder walk at startup. R on the downloads screen
	// rescans when the index and the disk have drifted apart.
	downloader.Load()

	store.WarmHistory()

	// Boot pull: a signed-in account gets one background sync so history from
	// elsewhere is there before you go looking. Silent — the settings screen's
	// manual "sync now" is where the counts surface.
	if cfg.AutoSync {
		go store.AutoSyncPull(prog)
	}

	if firstRun {
		go prog.Send(toastMsg{text: "welcome — add your stream addons under 'addons'"})
	}
	if cfg.MpvPath == "" {
		go prog.Send(toastMsg{text: "mpv not found — set its path under 'settings'", isErr: true})
	}

	// cleanup must be idempotent: it runs on the normal exit path, and again
	// from the signal handler if we're killed before Run() returns.
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			kittyCleanup() // free terminal-side poster images, if any
			if ctx.cfg.CloseMpvOnExit {
				pl.Quit()
			} else {
				pl.Shutdown()
			}
			store.FlushHistory() // debounced writes mean the last few seconds are still in memory
			subsync.Cleanup()    // synced subtitles live in a temp dir of our own
		})
	}
	defer cleanup()

	// SIGTERM/SIGHUP don't go through Bubble Tea, so flush position and stop
	// mpv ourselves rather than orphaning a player that keeps advancing with
	// nothing recording where it got to.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-sigs
		cleanup()
		os.Exit(130)
	}()

	if _, err := prog.Run(); err != nil {
		cleanup()
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

	cleanup()
	fmt.Printf("\n  %s  %s\n\n", accent(appName), grey("bye ♡"))
}

func selfUpdate() bool {
	fmt.Println("Checking for a newer release...")
	tag, err := InstallUpdate(func(s string) { fmt.Println(s) })
	switch {
	case isUpdateUpToDate(err):
		fmt.Printf("%s %s is the latest release.\n", appName, version)
	case err != nil:
		fmt.Fprintln(os.Stderr, "error:", err)
		return false
	default:
		fmt.Printf("Updated %s from %s to %s.\n", appName, version, strings.TrimPrefix(tag, "v"))
	}
	return true
}

func usage() {
	fmt.Printf(`%s %s

  a terminal stremio client — no account, just addon manifest urls

  usage:
    %s [options] [search terms]

  options:
    -s,  --search          open search
    -sf, --search-first    search and open the first result
    -m,  --movies          movies
    -t,  --shows           tv shows
    -a,  --anime           anime
    -u,  --update          update to the latest release
    -v,  --version         print version
         --config          print the config directory
    -h,  --help            this

  examples:
    %s                     the main menu
    %s -a                  browse anime
    %s -s                  straight to the search box
    %s chuunibyou          search for it
    %s -sf -a chuunibyou   search anime, open the first hit

  config lives in %s
    config.json     mpv path, quality preference, downloads, appearance
    addons.json     your addon manifest urls (mode 0600)
    favourites.json
    history.json
`, appName, version, appName, appName, appName, appName, appName, appName, paths.ConfigDir())
}
