package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/10166/pingo/internal/app"
	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/macos"
	"github.com/egoist/mygo"
)

var appVersion = "1.1.0"

func main() {
	showVersion := flag.Bool("version", false, "print PinGo version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("PinGo v%s\n", appVersion)
		return
	}

	platform, err := macos.NewPlatform()
	if err != nil {
		log.Printf("pingo: macos platform init warning (%v), falling back to stub", err)
		platform = macos.NewStubPlatform()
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

	ctrl := NewAppController(platform, cfgStore, historyStore, mygoClipboard{})

	// Apply initial appearance (defaults to system Light/Dark) before creating windows.
	applyThemeSource(cfg.Appearance)

	// Run purely as a macOS menu-bar accessory app with zero Dock icon.
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)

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

func defaultHistoryDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, "Library", "Application Support")
	}
	return filepath.Join(base, "PinGo", "history")
}
