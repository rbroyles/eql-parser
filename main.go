package main

import (
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	logPath := flag.String("log", "", "Path to EverQuest log file")
	charName := flag.String("char", "", "Player character name")
	petName := flag.String("pet", "", "Active pet name")
	port := flag.Int("port", 8080, "HTTP server port")
	idleTimeout := flag.Int("idle-timeout", 7, "Seconds of combat inactivity before auto-splitting")

	flag.Parse()

	if *logPath == "" {
		*logPath = "sample_log.txt"
	}

	if _, err := os.Stat(*logPath); os.IsNotExist(err) {
		slog.Error("Log file not found", "path", *logPath)
		os.Exit(1)
	}

	state, err := NewStateManager(*logPath, *charName, *petName, *port, *idleTimeout)
	if err != nil {
		slog.Error("Failed to initialize state manager", "error", err)
		os.Exit(1)
	}

	state.RegisterHandlers()

	serverCh := make(chan error)
	go func() {
		slog.Info("Starting EQ Legends DPS Dashboard", "port", *port, "log", *logPath)
		err := http.ListenAndServe(fmt.Sprintf(":%d", *port), nil)
		serverCh <- err
	}()

	go func() {
		if err := state.TailLog(); err != nil {
			slog.Error("Log tailing stopped", "error", err)
		}
	}()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-sigChan:
		slog.Info("Received shutdown signal")
	case err := <-serverCh:
		slog.Error("Server error", "error", err)
	}
}
