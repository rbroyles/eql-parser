package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"
)

const loadoutsFile = "loadouts.json"

// A Loadout is a setup you played with: class trio, weapon, level and notes.
type Loadout struct {
	ID      int       `json:"id"`
	Classes [3]string `json:"classes"`
	Weapon  string    `json:"weapon"`
	Level   int       `json:"level"`
	Notes   string    `json:"notes"`
	Name    string    `json:"label"` // Label(), filled in when sent to the dashboard
}

// Label is the short name shown on encounters, e.g. "SK/Wiz/Enc · Bloodmoon · 60".
func (l *Loadout) Label() string {
	var classes []string
	for _, c := range l.Classes {
		if c = strings.TrimSpace(c); c != "" {
			classes = append(classes, c)
		}
	}
	parts := []string{}
	if len(classes) > 0 {
		parts = append(parts, strings.Join(classes, "/"))
	}
	if w := strings.TrimSpace(l.Weapon); w != "" {
		parts = append(parts, w)
	}
	if l.Level > 0 {
		parts = append(parts, fmt.Sprintf("%d", l.Level))
	}
	if len(parts) == 0 {
		if n := strings.TrimSpace(l.Notes); n != "" {
			return n
		}
		return fmt.Sprintf("Loadout %d", l.ID)
	}
	return strings.Join(parts, " · ")
}

func (l *Loadout) sameAs(o *Loadout) bool {
	for i := range l.Classes {
		if !strings.EqualFold(strings.TrimSpace(l.Classes[i]), strings.TrimSpace(o.Classes[i])) {
			return false
		}
	}
	return strings.EqualFold(strings.TrimSpace(l.Weapon), strings.TrimSpace(o.Weapon)) &&
		l.Level == o.Level &&
		strings.TrimSpace(l.Notes) == strings.TrimSpace(o.Notes)
}

// loadoutStore is what's saved in loadouts.json.
type loadoutStore struct {
	Loadouts []*Loadout `json:"loadouts"`
	// Timeline says which loadout was in use from when: an encounter gets the
	// last entry at or before its start.
	Timeline []loadoutChange `json:"timeline"`
	// Overrides tag single encounters by start time ("2006-01-02T15:04:05");
	// a loadout ID of 0 means "no loadout".
	Overrides map[string]int `json:"overrides"`
}

type loadoutChange struct {
	At        time.Time `json:"at"`
	LoadoutID int       `json:"loadout_id"`
}

func (s *State) loadLoadouts() {
	s.loadouts = loadoutStore{Overrides: map[string]int{}}
	data, err := os.ReadFile(dataPath(loadoutsFile))
	if err != nil {
		return
	}
	if err := json.Unmarshal(data, &s.loadouts); err != nil {
		slog.Error("Couldn't read loadouts file", "path", dataPath(loadoutsFile), "error", err)
		s.loadouts = loadoutStore{}
	}
	if s.loadouts.Overrides == nil {
		s.loadouts.Overrides = map[string]int{}
	}
	sort.Slice(s.loadouts.Timeline, func(i, j int) bool { return s.loadouts.Timeline[i].At.Before(s.loadouts.Timeline[j].At) })
}

func (s *State) saveLoadoutsUnsafe() {
	data, _ := json.MarshalIndent(s.loadouts, "", "  ")
	if err := os.WriteFile(dataPath(loadoutsFile), data, 0644); err != nil {
		slog.Error("Couldn't save loadouts file", "path", dataPath(loadoutsFile), "error", err)
	}
}

func (s *State) loadoutByIDUnsafe(id int) *Loadout {
	for _, l := range s.loadouts.Loadouts {
		if l.ID == id {
			return l
		}
	}
	return nil
}

// loadoutForUnsafe is the loadout an encounter starting at start is tagged with.
func (s *State) loadoutForUnsafe(start time.Time) *Loadout {
	if id, ok := s.loadouts.Overrides[start.Format(encounterTimeFormat)]; ok {
		return s.loadoutByIDUnsafe(id)
	}
	tl := s.loadouts.Timeline
	i := sort.Search(len(tl), func(i int) bool { return tl[i].At.After(start) })
	if i == 0 {
		return nil
	}
	return s.loadoutByIDUnsafe(tl[i-1].LoadoutID)
}

// currentLoadoutUnsafe is the loadout in use now (the latest timeline entry).
func (s *State) currentLoadoutUnsafe() *Loadout {
	if n := len(s.loadouts.Timeline); n > 0 {
		return s.loadoutByIDUnsafe(s.loadouts.Timeline[n-1].LoadoutID)
	}
	return nil
}

// findOrAddLoadoutUnsafe returns the saved loadout matching l, saving l as a
// new one if there isn't one.
func (s *State) findOrAddLoadoutUnsafe(l Loadout) *Loadout {
	for _, existing := range s.loadouts.Loadouts {
		if existing.sameAs(&l) {
			return existing
		}
	}
	next := 1
	for _, existing := range s.loadouts.Loadouts {
		next = max(next, existing.ID+1)
	}
	l.ID = next
	l.Name = ""
	s.loadouts.Loadouts = append(s.loadouts.Loadouts, &l)
	return &l
}

// UseLoadout makes l the current loadout from now on. With tagRange, the
// encounters in the time range being reviewed are tagged with it too.
func (s *State) UseLoadout(l Loadout, tagRange bool) *Loadout {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rangeStart, rangeEnd time.Time
	if tagRange {
		rangeStart, rangeEnd = s.filterStart, s.filterEnd
	}
	saved := s.findOrAddLoadoutUnsafe(l)
	if cur := s.currentLoadoutUnsafe(); cur == nil || cur.ID != saved.ID {
		s.loadouts.Timeline = append(s.loadouts.Timeline, loadoutChange{At: time.Now(), LoadoutID: saved.ID})
	}
	if !rangeStart.IsZero() || !rangeEnd.IsZero() {
		for _, enc := range s.encounters {
			if (rangeStart.IsZero() || !enc.Start.Before(rangeStart)) && (rangeEnd.IsZero() || !enc.Start.After(rangeEnd)) {
				s.loadouts.Overrides[enc.Start.Format(encounterTimeFormat)] = saved.ID
			}
		}
	}
	s.saveLoadoutsUnsafe()
	s.encVersion++
	return saved
}

// TagEncounter sets the loadout for the encounter starting at start (ID 0
// for none).
func (s *State) TagEncounter(start string, loadoutID int) error {
	if _, err := time.ParseInLocation(encounterTimeFormat, start, time.Local); err != nil {
		return fmt.Errorf("can't read the encounter time %q", start)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if loadoutID != 0 && s.loadoutByIDUnsafe(loadoutID) == nil {
		return fmt.Errorf("there's no loadout %d", loadoutID)
	}
	s.loadouts.Overrides[start] = loadoutID
	s.saveLoadoutsUnsafe()
	s.encVersion++
	return nil
}

// loadoutsForSnapshotUnsafe lists saved loadouts with their labels.
func (s *State) loadoutsForSnapshotUnsafe() []Loadout {
	out := make([]Loadout, 0, len(s.loadouts.Loadouts))
	for _, l := range s.loadouts.Loadouts {
		c := *l
		c.Name = l.Label()
		out = append(out, c)
	}
	return out
}
