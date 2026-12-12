package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"time"
)

//go:embed web
var webAssets embed.FS

type ControlRequest struct {
	Action     string `json:"action"` // "start", "stop", "clear", "set_mode", "set_pet", "set_char", "set_pet_owner", "set_time_range", "remove_player"
	Mode       string `json:"mode"`
	PetName    string `json:"pet_name"`
	CharName   string `json:"char_name"`
	OwnerName  string `json:"owner_name"`
	PlayerName string `json:"player_name"`
	StartTime  string `json:"start_time"`
	EndTime    string `json:"end_time"`
}

type BenchmarkRequest struct {
	Note string `json:"note"`
}

func (s *State) RegisterHandlers() {
	// Serve static web UI
	webFS, _ := fs.Sub(webAssets, "web")
	http.Handle("/", http.FileServer(http.FS(webFS)))

	// SSE events stream
	http.HandleFunc("/events", s.eventsHandler)

	// REST Control API
	http.HandleFunc("/api/control", s.controlHandler)

	// Benchmarks API
	http.HandleFunc("/api/benchmarks", s.benchmarksHandler)

	// Favicon handler
	http.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s *State) eventsHandler(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			snap := s.GetSnapshot()
			data, err := json.Marshal(snap)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		}
	}
}

func (s *State) controlHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req ControlRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	switch req.Action {
	case "start":
		s.ManualStart()
	case "stop":
		s.ManualStop()
	case "clear":
		s.ClearEncounter()
	case "set_mode":
		s.SetMode(req.Mode)
	case "set_pet":
		s.SetPetName(req.PetName)
	case "set_char":
		s.mu.Lock()
		s.charName = req.CharName
		s.mu.Unlock()
	case "set_pet_owner":
		s.SetPetOwner(req.PetName, req.OwnerName)
	case "set_time_range":
		s.SetTimeRange(req.StartTime, req.EndTime, req.Mode)
	case "remove_player":
		s.RemovePlayer(req.PlayerName)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.GetSnapshot())
}

func (s *State) benchmarksHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.mu.RLock()
		defer s.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.benchmarks)

	case http.MethodPost:
		var req BenchmarkRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		b := s.SaveBenchmark(req.Note)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(b)

	case http.MethodDelete:
		idStr := r.URL.Query().Get("id")
		if id, err := strconv.Atoi(idStr); err == nil {
			s.DeleteBenchmark(id)
		}
		w.WriteHeader(http.StatusOK)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
