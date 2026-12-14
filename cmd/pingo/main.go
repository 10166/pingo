package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/10166/pingo/internal/app"
	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/platform"
	"github.com/egoist/mygo"
)

var appVersion = "1.2.2"

var thirdPartyNotices string

// Platform helpers run before the app loads preferences or registers hotkeys.
var workerMain func() error

func main() {
	if workerMain != nil {
		if err := workerMain(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	// Packaged builds may override mygo.json's version at build time.
	if version := mygo.App.Version(); version != "" {
		appVersion = version
	}
	showNotices := flag.Bool("notices", false, "print bundled third-party notices and exit")
	showVersion := flag.Bool("version", false, "print PinGo version and exit")
	flag.Parse()

	if *showNotices {
		fmt.Print(thirdPartyNotices)
		return
	}

	if *showVersion {
		fmt.Printf("PinGo v%s\n", appVersion)
		return
	}

	plat, err := newPlatform()
	if err != nil {
		log.Printf("pingo: platform init warning (%v), falling back to stub", err)
		plat = platform.NewStub()
	}

	cfgStore, err := app.NewDefaultConfigStore()
	if err != nil {
		log.Printf("pingo: config store warning: %v", err)
	}
	cfg := core.DefaultConfig()
	if cfgStore != nil {
		if loaded, loadErr := cfgStore.Load(); loadErr == nil {
			cfg = loaded
		}
	}

	historyDir := defaultHistoryDir()
	historyStore, err := app.NewDiskHistoryStore(historyDir, cfg.History.MaxEntries)
	if err != nil {
		log.Printf("pingo: history store warning: %v", err)
	}

	ctrl := NewAppController(plat, cfgStore, historyStore, mygoClipboard{})

	// Apply initial appearance (defaults to system Light/Dark) before creating windows.
	applyThemeSource(cfg.Appearance)

	configurePlatformApp()

	mygo.App.WhenReady(func() {
		ctrl.Start()
	})
	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		ctrl.Shutdown()
	})

	if err := mygo.App.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "pingo: %v\n", err)
		os.Exit(1)
	}
}

// defaultHistoryDir returns the per-user config location of the screenshot history.
func defaultHistoryDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		home, _ := os.UserHomeDir()
		switch runtime.GOOS {
		case "windows":
			base = filepath.Join(home, "AppData", "Roaming")
		case "darwin":
			base = filepath.Join(home, "Library", "Application Support")
		default:
			base = filepath.Join(home, ".config")
		}
	}
	return filepath.Join(base, "PinGo", "history")
}
