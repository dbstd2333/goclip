package main

import (
	"log"
	"runtime/debug"

	"github.com/egoist/mygo"

	"goclip/internal/config"
	"goclip/internal/store"
	"goclip/internal/uiapp"
)

func main() {
	// Keep Go runtime heap soft limit tight for a quiet menu bar utility.
	debug.SetMemoryLimit(64 << 20)

	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	dataDir, err := config.DataDir()
	if err != nil {
		log.Fatalf("goclip: resolve data dir: %v", err)
	}
	cfg, err := config.Load(dataDir)
	if err != nil {
		log.Printf("goclip: load config failed, using defaults: %v", err)
		cfg = config.Default()
	}
	st, err := store.Open(dataDir)
	if err != nil {
		log.Fatalf("goclip: open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	uiApp := uiapp.New(dataDir, st, cfg)

	mygo.App.SetName(config.AppName)
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {}) // keep running in menu bar
	mygo.App.OnSecondInstance(func([]string, string) {
		uiApp.ShowPanel()
	})
	mygo.App.WhenReady(uiApp.Ready)

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
