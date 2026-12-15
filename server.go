package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webAssets embed.FS

type ControlRequest struct {
	Action     string  `json:"action"` // "start", "stop", "clear", "set_mode", "set_pet", "set_char", "set_pet_owner", "set_time_range", "remove_player", "mark_enemy", "unmark_enemy"
	Mode       string  `json:"mode"`
	PetName    string  `json:"pet_name"`
	CharName   string  `json:"char_name"`
	OwnerName  string  `json:"owner_name"`
	PlayerName string  `json:"player_name"`
	StartTime  string  `json:"start_time"`
	EndTime    string  `json:"end_time"`
	Seconds    int     `json:"seconds"`    // set_split
	Loadout    Loadout `json:"loadout"`    // use_loadout
	TagRange   bool    `json:"tag_range"`  // use_loadout: also tag the reviewed range
	LoadoutID  int     `json:"loadout_id"` // tag_encounter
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

	// Load a log file by path (parses it up front, then follows it live)
	http.HandleFunc("/api/load-file", s.loadFileHandler)

	// Encounter list, newest first, with search
	http.HandleFunc("/api/encounters", s.encountersHandler)

	// Death recaps for one encounter, play sessions, and personal bests
	http.HandleFunc("/api/deaths", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		deaths := s.DeathsForEncounter(r.URL.Query().Get("start"))
		if deaths == nil {
			deaths = []*Death{}
		}
		json.NewEncoder(w).Encode(deaths)
	})
	http.HandleFunc("/api/sessions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.Sessions())
	})
	http.HandleFunc("/api/bests", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.PersonalBests())
	})

	// List a folder on this machine for the file browser
	http.HandleFunc("/api/browse", s.browseHandler)

	// Favicon handler - serve SVG favicon
	http.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		webFS, _ := fs.Sub(webAssets, "web")
		http.ServeFileFS(w, r, webFS, "favicon.svg")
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

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if s.parsing.Load() {
				continue // the page keeps its current view until the reread finishes
			}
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
		s.SaveConfig()
	case "set_pet_owner":
		s.SetPetOwner(req.PetName, req.OwnerName)
	case "set_time_range":
		if err := s.SetTimeRange(req.StartTime, req.EndTime, req.Mode); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	case "set_split":
		if err := s.SetSplitGap(req.Seconds); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.SaveConfig(); err != nil {
			slog.Error("Failed to save config", "error", err)
		}
	case "use_loadout":
		s.UseLoadout(req.Loadout, req.TagRange)
	case "tag_encounter":
		if err := s.TagEncounter(req.StartTime, req.LoadoutID); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	case "mark_enemy":
		s.SetEnemy(req.PlayerName, true)
	case "unmark_enemy":
		s.SetEnemy(req.PlayerName, false)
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

type LoadFileRequest struct {
	Path string `json:"path"`
}

// loadFileHandler takes a path on this machine rather than an upload: the
// browser only ever sends a copy of a file, and a copy can't be followed for
// live mode while EverQuest keeps writing to the real log.
func (s *State) loadFileHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req LoadFileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	path := strings.TrimSpace(req.Path)
	path = strings.Trim(path, "\"'")
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	if path == "" {
		http.Error(w, "No path given", http.StatusBadRequest)
		return
	}

	if err := s.LoadLog(path); err != nil {
		http.Error(w, "Could not load log file: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.SaveConfig(); err != nil {
		slog.Error("Failed to save config", "error", err)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.GetSnapshot())
}

type BrowseEntry struct {
	Name     string    `json:"name"`
	IsDir    bool      `json:"is_dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// browseHandler lists a folder so the UI can pick a log file by its real path.
// With no dir it starts in the current log's folder, or the home folder.
func (s *State) browseHandler(w http.ResponseWriter, r *http.Request) {
	dir := strings.TrimSpace(r.URL.Query().Get("dir"))
	if dir == "" {
		s.mu.RLock()
		if s.logPath != "" {
			dir = filepath.Dir(s.logPath)
		}
		s.mu.RUnlock()
	}
	if dir == "" || dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			home = "/"
		}
		if strings.HasPrefix(dir, "~/") {
			dir = filepath.Join(home, dir[2:])
		} else {
			dir = home
		}
	}
	dir, _ = filepath.Abs(dir)

	items, err := os.ReadDir(dir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	entries := make([]BrowseEntry, 0, len(items))
	for _, it := range items {
		if strings.HasPrefix(it.Name(), ".") {
			continue
		}
		info, err := it.Info()
		if err != nil {
			continue
		}
		isDir := info.IsDir()
		if info.Mode()&os.ModeSymlink != 0 {
			if target, err := os.Stat(filepath.Join(dir, it.Name())); err == nil {
				isDir = target.IsDir()
			}
		}
		entries = append(entries, BrowseEntry{Name: it.Name(), IsDir: isDir, Size: info.Size(), Modified: info.ModTime()})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := filepath.Dir(dir)
	if parent == dir {
		parent = ""
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"dir":     dir,
		"parent":  parent,
		"entries": entries,
	})
}

// encountersHandler serves /api/encounters?q=trakanon&offset=0&limit=100.
func (s *State) encountersHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 || limit > 1000 {
		limit = 200
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.Encounters(q.Get("q"), max(offset, 0), limit))
}
