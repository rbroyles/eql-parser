package main

import (
	"bufio"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type TargetData struct {
	Name        string    `json:"name"`
	MeleeDamage int64     `json:"melee_damage"`
	SpellDamage int64     `json:"spell_damage"`
	DotDamage   int64     `json:"dot_damage"`
	PetDamage   int64     `json:"pet_damage"`
	TotalDamage int64     `json:"total_damage"`
	Hits        int64     `json:"hits"`
	MaxHit      int64     `json:"max_hit"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
	IsDead      bool      `json:"is_dead"`
}

type PetData struct {
	Name          string           `json:"name"`
	TotalDamage   int64            `json:"total_damage"`
	MeleeDamage   int64            `json:"melee_damage"`
	SpellDamage   int64            `json:"spell_damage"`
	DotDamage     int64            `json:"dot_damage"`
	Hits          int64            `json:"hits"`
	MaxHit        int64            `json:"max_hit"`
	DPS           float64          `json:"dps"`
	MeleeSubTypes map[string]int64 `json:"melee_sub_types"`
	SpellSubTypes map[string]int64 `json:"spell_sub_types"`
	DotSubTypes   map[string]int64 `json:"dot_sub_types"`
}

type PlayerData struct {
	Name          string              `json:"name"`
	TotalDamage   int64               `json:"total_damage"`
	MeleeDamage   int64               `json:"melee_damage"`
	SpellDamage   int64               `json:"spell_damage"`
	DotDamage     int64               `json:"dot_damage"`
	PetDamage     int64               `json:"pet_damage"`
	HealingDone   int64               `json:"healing_done"`
	Hits          int64               `json:"hits"`
	MaxHit        int64               `json:"max_hit"`
	DPS           float64             `json:"dps"`
	MeleeSubTypes map[string]int64    `json:"melee_sub_types"`
	SpellSubTypes map[string]int64    `json:"spell_sub_types"`
	DotSubTypes   map[string]int64    `json:"dot_sub_types"`
	Pets          map[string]*PetData `json:"pets"`
}

type Benchmark struct {
	ID        int       `json:"id"`
	DPS       float64   `json:"dps"`
	Duration  float64   `json:"duration_seconds"`
	Timestamp time.Time `json:"timestamp"`
	Note      string    `json:"note"`
}

type StateSnapshot struct {
	Mode          string           `json:"mode"`
	Status        string           `json:"status"`
	TotalDamage   int64            `json:"total_damage"`
	MeleeDamage   int64            `json:"melee_damage"`
	SpellDamage   int64            `json:"spell_damage"`
	DotDamage     int64            `json:"dot_damage"`
	PetDamage     int64            `json:"pet_damage"`
	HealingDone   int64            `json:"healing_done"`
	IncomingDmg   int64            `json:"incoming_damage"`
	Criticals     int64            `json:"criticals"`
	Resists       int64            `json:"resists"`
	Procs         int64            `json:"procs"`
	MissCount     int64            `json:"miss_count"`
	StartTime     time.Time        `json:"start_time"`
	Duration      float64          `json:"duration_seconds"`
	EncounterDPS  float64          `json:"encounter_dps"`
	Rolling10sDPS float64          `json:"rolling_10s_dps"`
	Rolling30sDPS float64          `json:"rolling_30s_dps"`
	Targets       []*TargetData    `json:"targets"`
	Players       []*PlayerData    `json:"players"`
	MeleeSubTypes map[string]int64 `json:"melee_sub_types"`
	SpellSubTypes map[string]int64 `json:"spell_sub_types"`
	DotSubTypes   map[string]int64 `json:"dot_sub_types"`
	Benchmarks    []*Benchmark     `json:"benchmarks"`
	CharName      string           `json:"char_name"`
	PetName       string           `json:"pet_name"`
	FilterStart   string           `json:"filter_start"`
	FilterEnd     string           `json:"filter_end"`
	ObservedPets  []string         `json:"observed_pets"`
	PartyMembers  []*PlayerData    `json:"party_members"`
	HealNeeded    []*TargetData    `json:"heal_needed"`
}

type DamageRecord struct {
	Timestamp time.Time
	Amount    int64
}

type State struct {
	mu          sync.RWMutex
	logPath     string
	charName    string
	petName     string
	port        int
	idleTimeout time.Duration
	mode        string
	started     bool
	stopped     bool

	startTime time.Time
	endTime   time.Time

	totalDamage int64
	meleeDamage int64
	spellDamage int64
	dotDamage   int64
	petDamage   int64
	healingDone int64
	incomingDmg int64
	criticals   int64
	resists     int64
	procs       int64
	missCount   int64

	targets       map[string]*TargetData
	healTargets   map[string]*TargetData
	players       map[string]*PlayerData
	petOwners     map[string]string
	charmedMobs   map[string]string
	meleeSubTypes map[string]int64
	spellSubTypes map[string]int64
	dotSubTypes   map[string]int64
	damageHistory []DamageRecord

	benchmarks   []*Benchmark
	lastActivity time.Time
	filterStart  time.Time
	filterEnd    time.Time
	classifier   *EntityClassifier
}

func NewStateManager(logPath, charName, petName string, port int, idleTimeoutSec int) (*State, error) {
	if charName == "" {
		charName = extractCharName(logPath)
	}

	s := &State{
		logPath:       logPath,
		charName:      charName,
		petName:       petName,
		port:          port,
		idleTimeout:   time.Duration(idleTimeoutSec) * time.Second,
		mode:          "auto",
		startTime:     time.Now(),
		lastActivity:  time.Now(),
		targets:       make(map[string]*TargetData),
		healTargets:   make(map[string]*TargetData),
		players:       make(map[string]*PlayerData),
		petOwners:     make(map[string]string),
		charmedMobs:   make(map[string]string),
		meleeSubTypes: make(map[string]int64),
		spellSubTypes: make(map[string]int64),
		dotSubTypes:   make(map[string]int64),
		damageHistory: make([]DamageRecord, 0),
		benchmarks:    make([]*Benchmark, 0),
		classifier:    NewEntityClassifier(charName, nil),
	}

	s.loadBenchmarks()
	return s, nil
}

func extractCharName(path string) string {
	parts := strings.Split(path, "/")
	filename := parts[len(parts)-1]
	if strings.HasPrefix(filename, "eqlog_") {
		trimmed := strings.TrimPrefix(filename, "eqlog_")
		idx := strings.Index(trimmed, "_")
		if idx > 0 {
			return trimmed[:idx]
		}
	}
	return "Player"
}

func (s *State) loadBenchmarks() {
	data, err := os.ReadFile("benchmarks.json")
	if err != nil {
		return
	}
	var benchmarks []*Benchmark
	if json.Unmarshal(data, &benchmarks) == nil {
		s.benchmarks = benchmarks
	}
}

func (s *State) SaveBenchmark(note string) *Benchmark {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := s.getSnapshotUnsafe()
	b := &Benchmark{
		ID:        len(s.benchmarks) + 1,
		DPS:       snap.EncounterDPS,
		Duration:  snap.Duration,
		Timestamp: time.Now(),
		Note:      note,
	}
	s.benchmarks = append(s.benchmarks, b)

	data, _ := json.MarshalIndent(s.benchmarks, "", "  ")
	_ = os.WriteFile("benchmarks.json", data, 0644)
	return b
}

func (s *State) DeleteBenchmark(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	filtered := make([]*Benchmark, 0)
	for _, b := range s.benchmarks {
		if b.ID != id {
			filtered = append(filtered, b)
		}
	}
	s.benchmarks = filtered
	data, _ := json.MarshalIndent(s.benchmarks, "", "  ")
	_ = os.WriteFile("benchmarks.json", data, 0644)
}

func (s *State) SetMode(mode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mode = mode
}

func (s *State) SetPetName(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.petName = name
}

func (s *State) SetPetOwner(petName, ownerName string) {
	s.mu.Lock()
	s.petOwners[petName] = ownerName
	s.mu.Unlock()

	s.ReparseLog()
}

func (s *State) resetTrackingUnsafe(preservePetOwners bool) {
	s.startTime = time.Time{}
	s.endTime = time.Time{}
	s.lastActivity = time.Time{}
	s.totalDamage = 0
	s.meleeDamage = 0
	s.spellDamage = 0
	s.dotDamage = 0
	s.petDamage = 0
	s.healingDone = 0
	s.incomingDmg = 0
	s.criticals = 0
	s.resists = 0
	s.procs = 0
	s.missCount = 0
	s.targets = make(map[string]*TargetData)
	s.healTargets = make(map[string]*TargetData)
	s.players = make(map[string]*PlayerData)
	if !preservePetOwners {
		s.petOwners = make(map[string]string)
		s.charmedMobs = make(map[string]string)
	}
	s.meleeSubTypes = make(map[string]int64)
	s.spellSubTypes = make(map[string]int64)
	s.dotSubTypes = make(map[string]int64)
	s.damageHistory = make([]DamageRecord, 0)
	s.classifier = NewEntityClassifier(s.charName, nil)
}

func (s *State) ReparseLog() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reparseLogUnsafe(true)
}

func (s *State) ManualStart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetTrackingUnsafe(true)
	s.started = true
	s.stopped = false
	s.startTime = time.Now()
}

func (s *State) ManualStop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	s.endTime = time.Now()
}

func (s *State) ClearEncounter() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetTrackingUnsafe(true)
	s.startTime = time.Now()
	// Clear filter times on encounter clear so pickers reset to default
	s.filterStart = time.Time{}
	s.filterEnd = time.Time{}
}

func (s *State) RemovePlayer(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.players {
		if strings.EqualFold(k, name) {
			delete(s.players, k)
			break
		}
	}
}

func (s *State) SetTimeRange(startTimeStr, endTimeStr string, mode string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.mode = mode
	if startTimeStr != "" {
		if t, err := time.Parse("2006-01-02T15:04", startTimeStr); err == nil {
			s.filterStart = t
		} else if t, err := time.Parse(time.RFC3339, startTimeStr); err == nil {
			s.filterStart = t
		}
	} else {
		s.filterStart = time.Time{}
	}

	if endTimeStr != "" {
		if t, err := time.Parse("2006-01-02T15:04", endTimeStr); err == nil {
			s.filterEnd = t
		} else if t, err := time.Parse(time.RFC3339, endTimeStr); err == nil {
			s.filterEnd = t
		}
	} else {
		s.filterEnd = time.Time{}
	}

	s.reparseLogUnsafe(true)
}

func (s *State) reparseLogUnsafe(preservePetOwners bool) {
	s.resetTrackingUnsafe(preservePetOwners)
	for pet := range s.petOwners {
		s.classifier.roles[strings.ToLower(pet)] = RolePet
	}
	s.started = true
	s.stopped = false

	file, err := os.Open(s.logPath)
	if err != nil {
		return
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	lineCount := 0
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			lineCount++
			s.handleLineUnsafe(line)
		}
		if err != nil {
			break
		}
	}
	slog.Info("Reparsed log file", "path", s.logPath, "lines_read", lineCount, "total_damage", s.totalDamage)
}

func (s *State) HandleLine(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handleLineUnsafe(line)
}

func (s *State) normalizePlayerName(name string) string {
	clean := strings.TrimSpace(name)
	if clean == "" || strings.EqualFold(clean, "YOU") || strings.EqualFold(clean, "Self") {
		if s.charName != "" {
			return s.charName
		}
		return "Player"
	}
	return clean
}

func (s *State) getOrCreatePlayerUnsafe(name string) *PlayerData {
	canonical := s.normalizePlayerName(name)
	for existingKey, p := range s.players {
		if strings.EqualFold(existingKey, canonical) {
			if p.Pets == nil {
				p.Pets = make(map[string]*PetData)
			}
			return p
		}
	}
	p := &PlayerData{
		Name:          canonical,
		MeleeSubTypes: make(map[string]int64),
		SpellSubTypes: make(map[string]int64),
		DotSubTypes:   make(map[string]int64),
		Pets:          make(map[string]*PetData),
	}
	s.players[canonical] = p
	return p
}

func (s *State) handleLineUnsafe(line string) {
	timestamp, msg, ok := ParseLogLine(line)
	if !ok {
		return
	}

	if !s.filterStart.IsZero() && timestamp.Before(s.filterStart) {
		return
	}
	if !s.filterEnd.IsZero() && timestamp.After(s.filterEnd) {
		return
	}

	// Check for slain / death messages
	var slainTarget string
	if strings.HasPrefix(msg, "You have slain ") {
		slainTarget = strings.TrimSuffix(strings.TrimPrefix(msg, "You have slain "), "!")
	} else if idx := strings.Index(msg, " has been slain by "); idx != -1 {
		slainTarget = msg[:idx]
	} else if idx := strings.Index(msg, " was slain by "); idx != -1 {
		slainTarget = msg[:idx]
	}

	if slainTarget != "" {
		targetName := cleanEntityName(slainTarget)
		_, targetIsPet := extractPetOwner(targetName)
		if targetName != "" && !strings.EqualFold(targetName, "YOU") && !s.classifier.IsPlayer(targetName) && !targetIsPet {
			if t, exists := s.targets[targetName]; exists {
				t.IsDead = true
				if timestamp.After(t.LastSeen) {
					t.LastSeen = timestamp
				}
			} else {
				s.targets[targetName] = &TargetData{
					Name:      targetName,
					FirstSeen: timestamp,
					LastSeen:  timestamp,
					IsDead:    true,
				}
			}
		}
	}

	event, matched := ParseCombatMessage(msg, s.charName, s.petName, s.classifier)
	if !matched {
		return
	}

	if event.DamageType == "Charm" {
		charmedName := cleanEntityName(event.Target)
		s.petName = charmedName
		s.charmedMobs[strings.ToLower(charmedName)] = s.normalizePlayerName(s.charName)
		return
	}

	// Clear charmed pet state when charm wears off
	if strings.Contains(msg, "Your charm spell has worn off.") || strings.Contains(msg, "You lose control of your pet.") {
		s.charmedMobs = make(map[string]string)
		s.petName = ""
		return
	}

	if s.mode == "auto" {
		if !s.started || s.stopped {
			s.resetTrackingUnsafe(true)
			s.started = true
			s.stopped = false
			s.startTime = timestamp
		}
	} else if s.mode == "manual" && (!s.started || s.stopped) {
		return
	} else if s.stopped {
		return
	}

	if s.startTime.IsZero() || timestamp.Before(s.startTime) {
		s.startTime = timestamp
	}
	if timestamp.After(s.endTime) {
		s.endTime = timestamp
	}
	s.lastActivity = timestamp

	switch event.DamageType {
	case "Healing":
		s.healingDone += event.Amount
		p := s.getOrCreatePlayerUnsafe(event.Source)
		p.HealingDone += event.Amount

		healTarget := cleanEntityName(event.Target)
		if healTarget == "" || strings.EqualFold(healTarget, "YOU") || strings.EqualFold(healTarget, "himself") || strings.EqualFold(healTarget, "herself") || strings.EqualFold(healTarget, "itself") || strings.EqualFold(healTarget, "Self") {
			healTarget = p.Name
		}
		if ht, exists := s.healTargets[healTarget]; exists {
			ht.Hits++
			ht.TotalDamage += event.Amount
			if event.Amount > ht.MaxHit {
				ht.MaxHit = event.Amount
			}
		} else {
			s.healTargets[healTarget] = &TargetData{
				Name:        healTarget,
				TotalDamage: event.Amount,
				Hits:        1,
				MaxHit:      event.Amount,
				FirstSeen:   timestamp,
				LastSeen:    timestamp,
			}
		}
		return

	case "Incoming":
		s.incomingDmg += event.Amount
		return

	case "Resist":
		s.resists++
		return

	case "Proc":
		s.procs++
		return
	}

	if strings.EqualFold(event.SubType, "crit") || strings.EqualFold(event.SubType, "Critical") {
		s.criticals++
	}

	s.totalDamage += event.Amount

	source := event.Source
	petName := event.PetName

	if charmer, isCharmed := s.charmedMobs[strings.ToLower(source)]; isCharmed && event.DamageType != "Incoming" {
		petName = source + " (Charmed)"
		source = charmer
	}

	if petName == "" && isPetSource(source, s.petName, s.petOwners) {
		petName = source
	}
	if petName != "" {
		if owner, ok := s.petOwners[petName]; ok && owner != "" {
			source = owner
		} else if owner, ok := extractPetOwner(petName); ok && owner != "" {
			s.petOwners[petName] = owner
			source = owner
		} else if s.petName != "" && strings.EqualFold(petName, s.petName) {
			source = s.charName
		} else {
			source = s.charName
		}
	}

	p := s.getOrCreatePlayerUnsafe(source)
	p.Hits++
	p.TotalDamage += event.Amount
	if event.Amount > p.MaxHit {
		p.MaxHit = event.Amount
	}

	if petName != "" {
		p.PetDamage += event.Amount
		s.petDamage += event.Amount

		pet, petExists := p.Pets[petName]
		if !petExists {
			pet = &PetData{
				Name:          petName,
				MeleeSubTypes: make(map[string]int64),
				SpellSubTypes: make(map[string]int64),
				DotSubTypes:   make(map[string]int64),
			}
			p.Pets[petName] = pet
		}
		pet.Hits++
		pet.TotalDamage += event.Amount
		if event.Amount > pet.MaxHit {
			pet.MaxHit = event.Amount
		}
		switch event.DamageType {
		case "Melee":
			pet.MeleeDamage += event.Amount
		case "Spell":
			pet.SpellDamage += event.Amount
		case "DoT":
			pet.DotDamage += event.Amount
		}
		subLower := strings.ToLower(event.SubType)
		if event.SubType != "" && subLower != "melee" && subLower != "spell" && subLower != "dot" {
			label := event.SubType
			if subLower == "crit" || subLower == "critical" {
				label = "Critical"
			}
			if event.DamageType == "Melee" {
				pet.MeleeSubTypes[label] += event.Amount
			} else if event.DamageType == "Spell" {
				pet.SpellSubTypes[label] += event.Amount
			} else if event.DamageType == "DoT" {
				pet.DotSubTypes[label] += event.Amount
			}
		}
	} else {
		switch event.DamageType {
		case "Melee":
			p.MeleeDamage += event.Amount
			s.meleeDamage += event.Amount
		case "Spell":
			p.SpellDamage += event.Amount
			s.spellDamage += event.Amount
		case "DoT":
			p.DotDamage += event.Amount
			s.dotDamage += event.Amount
		case "Pet":
			p.PetDamage += event.Amount
			s.petDamage += event.Amount
		}
	}

	// Subtype breakdown (keep "Critical" so it renders inside Melee, Spells, and DoTs dropdowns)
	subLower := strings.ToLower(event.SubType)
	if event.SubType != "" && subLower != "melee" && subLower != "spell" && subLower != "dot" && subLower != "incoming" && subLower != "heal" {
		label := event.SubType
		if subLower == "crit" || subLower == "critical" {
			label = "Critical"
		}
		if event.DamageType == "Melee" || event.DamageType == "Pet" {
			if p.MeleeSubTypes == nil {
				p.MeleeSubTypes = make(map[string]int64)
			}
			p.MeleeSubTypes[label] += event.Amount
			s.meleeSubTypes[label] += event.Amount
		} else if event.DamageType == "Spell" {
			if p.SpellSubTypes == nil {
				p.SpellSubTypes = make(map[string]int64)
			}
			p.SpellSubTypes[label] += event.Amount
			s.spellSubTypes[label] += event.Amount
		} else if event.DamageType == "DoT" {
			if p.DotSubTypes == nil {
				p.DotSubTypes = make(map[string]int64)
			}
			p.DotSubTypes[label] += event.Amount
			s.dotSubTypes[label] += event.Amount
		}
	}

	// Guard: Never record players, "YOU", or owned pets as Encounter Targets
	cleanTarget := cleanEntityName(event.Target)
	_, targetIsOwnedPet := extractPetOwner(cleanTarget)
	if cleanTarget == "" || strings.EqualFold(cleanTarget, "YOU") || s.classifier.IsPlayer(cleanTarget) || targetIsOwnedPet {
		return
	}

	t, exists := s.targets[cleanTarget]
	if !exists {
		t = &TargetData{
			Name:      cleanTarget,
			FirstSeen: timestamp,
			LastSeen:  timestamp,
		}
		s.targets[cleanTarget] = t
	} else {
		if t.FirstSeen.IsZero() || timestamp.Before(t.FirstSeen) {
			t.FirstSeen = timestamp
		}
		if timestamp.After(t.LastSeen) {
			t.LastSeen = timestamp
		}
	}
	t.Hits++
	t.TotalDamage += event.Amount
	if event.Amount > t.MaxHit {
		t.MaxHit = event.Amount
	}
	switch event.DamageType {
	case "Melee":
		t.MeleeDamage += event.Amount
	case "Spell":
		t.SpellDamage += event.Amount
	case "DoT":
		t.DotDamage += event.Amount
	case "Pet":
		t.PetDamage += event.Amount
	}

	s.damageHistory = append(s.damageHistory, DamageRecord{
		Timestamp: timestamp,
		Amount:    event.Amount,
	})
}

func (s *State) GetSnapshot() StateSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.getSnapshotUnsafe()
}

func (s *State) getSnapshotUnsafe() StateSnapshot {
	refTime := time.Now()
	if !s.lastActivity.IsZero() && time.Since(s.lastActivity) > 60*time.Second {
		refTime = s.lastActivity
	}

	duration := refTime.Sub(s.startTime).Seconds()
	if !s.endTime.IsZero() {
		duration = s.endTime.Sub(s.startTime).Seconds()
	} else if refTime == s.lastActivity && len(s.damageHistory) > 0 {
		duration = s.lastActivity.Sub(s.startTime).Seconds()
	}
	if duration < 1.0 {
		duration = 1.0
	}

	dps := float64(s.totalDamage) / duration

	var rolling10, rolling30 float64
	cutoff10 := refTime.Add(-10 * time.Second)
	cutoff30 := refTime.Add(-30 * time.Second)
	var sum10, sum30 int64

	for _, rec := range s.damageHistory {
		if rec.Timestamp.After(cutoff10) {
			sum10 += rec.Amount
		}
		if rec.Timestamp.After(cutoff30) {
			sum30 += rec.Amount
		}
	}
	rolling10 = float64(sum10) / 10.0
	rolling30 = float64(sum30) / 30.0

	// Build sorted Encounter Targets slice
	targetsSlice := make([]*TargetData, 0, len(s.targets))
	for _, t := range s.targets {
		targetsSlice = append(targetsSlice, t)
	}
	sort.Slice(targetsSlice, func(i, j int) bool {
		t1 := targetsSlice[i]
		t2 := targetsSlice[j]
		if t1.IsDead != t2.IsDead {
			return !t1.IsDead
		}
		if !t1.FirstSeen.Equal(t2.FirstSeen) {
			return t1.FirstSeen.After(t2.FirstSeen)
		}
		if !t1.LastSeen.Equal(t2.LastSeen) {
			return t1.LastSeen.After(t2.LastSeen)
		}
		return t1.Name < t2.Name
	})
	if len(targetsSlice) > 20 {
		targetsSlice = targetsSlice[:20]
	}

	// Build sorted Heal Targets slice
	healTargetsSlice := make([]*TargetData, 0, len(s.healTargets))
	for _, ht := range s.healTargets {
		healTargetsSlice = append(healTargetsSlice, ht)
	}
	sort.Slice(healTargetsSlice, func(i, j int) bool {
		return healTargetsSlice[i].TotalDamage > healTargetsSlice[j].TotalDamage
	})
	if len(healTargetsSlice) > 20 {
		healTargetsSlice = healTargetsSlice[:20]
	}

	// Build Players / PartyMembers slice with calculated DPS and deep-copied Pets
	players := make([]*PlayerData, 0, len(s.players))
	for _, p := range s.players {
		pCopy := *p
		if p.MeleeSubTypes != nil {
			pCopy.MeleeSubTypes = make(map[string]int64, len(p.MeleeSubTypes))
			for k, v := range p.MeleeSubTypes {
				pCopy.MeleeSubTypes[k] = v
			}
		}
		if p.SpellSubTypes != nil {
			pCopy.SpellSubTypes = make(map[string]int64, len(p.SpellSubTypes))
			for k, v := range p.SpellSubTypes {
				pCopy.SpellSubTypes[k] = v
			}
		}
		if p.DotSubTypes != nil {
			pCopy.DotSubTypes = make(map[string]int64, len(p.DotSubTypes))
			for k, v := range p.DotSubTypes {
				pCopy.DotSubTypes[k] = v
			}
		}
		if p.Pets != nil {
			pCopy.Pets = make(map[string]*PetData, len(p.Pets))
			for petName, pet := range p.Pets {
				petCopy := *pet
				petCopy.DPS = float64(petCopy.TotalDamage) / duration
				pCopy.Pets[petName] = &petCopy
			}
		}
		pCopy.DPS = float64(pCopy.TotalDamage) / duration
		players = append(players, &pCopy)
	}
	sort.Slice(players, func(i, j int) bool {
		return players[i].TotalDamage > players[j].TotalDamage
	})

	observedPetsMap := make(map[string]bool)
	for petName := range s.petOwners {
		observedPetsMap[petName] = true
	}
	if s.petName != "" {
		observedPetsMap[s.petName] = true
	}
	for _, p := range s.players {
		if !strings.EqualFold(p.Name, s.charName) {
			observedPetsMap[p.Name] = true
		}
		for petName := range p.Pets {
			observedPetsMap[petName] = true
		}
	}
	observedPets := make([]string, 0, len(observedPetsMap))
	for petName := range observedPetsMap {
		observedPets = append(observedPets, petName)
	}
	sort.Strings(observedPets)

	status := "Live"
	if s.stopped {
		status = "Stopped"
	} else if !s.filterStart.IsZero() || !s.filterEnd.IsZero() {
		status = "Review"
	} else if s.mode == "auto" && refTime == time.Now() && time.Since(s.lastActivity) > s.idleTimeout && s.totalDamage > 0 {
		status = "Idle"
	} else if refTime == s.lastActivity && s.totalDamage > 0 {
		status = "Complete"
	}

	var startStr, endStr string
	if !s.filterStart.IsZero() {
		startStr = s.filterStart.Format("2006-01-02T15:04")
	}
	if !s.filterEnd.IsZero() {
		endStr = s.filterEnd.Format("2006-01-02T15:04")
	}

	meleeSubsCopy := make(map[string]int64, len(s.meleeSubTypes))
	for k, v := range s.meleeSubTypes {
		meleeSubsCopy[k] = v
	}
	spellSubsCopy := make(map[string]int64, len(s.spellSubTypes))
	for k, v := range s.spellSubTypes {
		spellSubsCopy[k] = v
	}
	dotSubsCopy := make(map[string]int64, len(s.dotSubTypes))
	for k, v := range s.dotSubTypes {
		dotSubsCopy[k] = v
	}

	return StateSnapshot{
		Mode:          s.mode,
		Status:        status,
		TotalDamage:   s.totalDamage,
		MeleeDamage:   s.meleeDamage,
		SpellDamage:   s.spellDamage,
		DotDamage:     s.dotDamage,
		PetDamage:     s.petDamage,
		HealingDone:   s.healingDone,
		IncomingDmg:   s.incomingDmg,
		Criticals:     s.criticals,
		Resists:       s.resists,
		Procs:         s.procs,
		MissCount:     s.missCount,
		StartTime:     s.startTime,
		Duration:      duration,
		EncounterDPS:  dps,
		Rolling10sDPS: rolling10,
		Rolling30sDPS: rolling30,
		Targets:       targetsSlice,
		Players:       players,
		MeleeSubTypes: meleeSubsCopy,
		SpellSubTypes: spellSubsCopy,
		DotSubTypes:   dotSubsCopy,
		Benchmarks:    s.benchmarks,
		CharName:      s.charName,
		PetName:       s.petName,
		FilterStart:   startStr,
		FilterEnd:     endStr,
		ObservedPets:  observedPets,
		PartyMembers:  players,
		HealNeeded:    healTargetsSlice,
	}
}

func (s *State) TailLog() error {
	file, err := os.Open(s.logPath)
	if err != nil {
		return err
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	lineCount := 0
	initialDone := false

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			if !initialDone {
				lineCount++
			}
			s.HandleLine(line)
		}
		if err != nil {
			if err == io.EOF {
				if !initialDone {
					initialDone = true
					slog.Info("Finished parsing initial log file", "path", s.logPath, "lines_read", lineCount, "total_damage", s.totalDamage)
				}
				time.Sleep(100 * time.Millisecond)
				continue
			}
			return err
		}
	}
}
