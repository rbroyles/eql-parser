package main

import (
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
)

func main() {
	logPath := flag.String("log", "", "Path to EverQuest log file")
	charName := flag.String("char", "", "Player character name")
	petName := flag.String("pet", "", "Active pet name")
	port := flag.Int("port", 8085, "HTTP server port")
	host := flag.String("host", "127.0.0.1", "Address to listen on. The default only accepts connections from this computer; use 0.0.0.0 to allow other machines on your network")
	idleTimeout := flag.Int("idle-timeout", 7, "Seconds of combat inactivity before auto-splitting")
	noBrowser := flag.Bool("no-browser", false, "Don't open the dashboard in your browser on start")
	settingsDir := flag.String("data-dir", "", "Folder for settings (loadouts, enemies, config). Default: your user settings folder, e.g. %AppData%\\eql-dps on Windows or ~/.config/eql-dps on Linux")

	flag.Parse()

	if err := setUpDataDir(*settingsDir); err != nil {
		fail("Couldn't set up the settings folder", "error", err)
	}
	slog.Info("Settings folder", "path", dataDir)

	// The encounter split time set in the dashboard is remembered, unless
	// -idle-timeout is given.
	idleSet := false
	flag.Visit(func(f *flag.Flag) { idleSet = idleSet || f.Name == "idle-timeout" })
	if cfg := LoadConfig(); !idleSet && cfg.SplitSeconds > 0 {
		*idleTimeout = cfg.SplitSeconds
	}

	if *logPath != "" {
		if _, err := os.Stat(*logPath); err != nil {
			fail("Log file not found", "path", *logPath)
		}
	} else if cfg := LoadConfig(); cfg.LogPath != "" {
		// Reopen the file chosen in the UI last time, if it's still there.
		if _, err := os.Stat(cfg.LogPath); err == nil {
			*logPath = cfg.LogPath
			if *charName == "" {
				*charName = cfg.CharName
			}
		}
	}
	if *logPath == "" {
		slog.Info("No log file loaded yet; choose one in the dashboard")
	}

	state, err := NewStateManager("", *charName, *petName, *port, *idleTimeout)
	if err != nil {
		fail("Failed to initialize state manager", "error", err)
	}

	state.RegisterHandlers()

	url := "http://" + net.JoinHostPort(displayHost(*host), strconv.Itoa(*port))
	listener, err := net.Listen("tcp", net.JoinHostPort(*host, strconv.Itoa(*port)))
	if err != nil {
		// Most likely the dashboard is already running: show that one.
		if !*noBrowser {
			openBrowser(url)
		}
		fail("Couldn't start: the port is already in use. The dashboard may already be running (its window may be minimized), or use -port to pick another.", "url", url, "error", err)
	}

	serverCh := make(chan error)
	go func() {
		serverCh <- http.Serve(listener, localOnly(*host, http.DefaultServeMux))
	}()

	fmt.Printf("\nEQ Legends DPS is running at %s\nKeep this window open while you use it; close it to stop.\n\n", url)
	if !*noBrowser {
		if err := openBrowser(url); err != nil {
			slog.Info("Couldn't open the browser; open the address above yourself", "error", err)
		}
	}

	if *logPath != "" {
		if err := state.LoadLog(*logPath); err != nil {
			slog.Error("Failed to load log file", "path", *logPath, "error", err)
		}
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-sigChan:
		slog.Info("Received shutdown signal")
	case err := <-serverCh:
		slog.Error("Server error", "error", err)
	}
}
