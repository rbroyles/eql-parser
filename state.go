package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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
	Resisted    int64     `json:"resisted"`   // your spells and procs this mob resisted
	SpellHits   int64     `json:"spell_hits"` // your spells and procs that landed on it
	MaxHit      int64     `json:"max_hit"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
	IsDead      bool      `json:"is_dead"`
	Duration    float64   `json:"duration_seconds"`
	DPS         float64   `json:"dps"`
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
	Resists       int64            `json:"resists"`         // mobs resisting (or immune to) your spells
	ResistedByYou int64            `json:"resisted_by_you"` // mob spells you resisted
	ProcHits      map[string]int64 `json:"proc_hits"`       // "Proc: Reaving Strike" -> times it hit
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
	LogPath       string           `json:"log_path"`
	LogDays       []LogDay         `json:"log_days"`
	Enemies       []string         `json:"enemies"`

	EncounterVersion int64     `json:"encounter_version"`
	EncounterCount   int       `json:"encounter_count"`
	SplitSeconds     int       `json:"split_seconds"`
	Loadouts         []Loadout `json:"loadouts"`
	CurrentLoadoutID int       `json:"current_loadout_id"`
}

// LogDay is one calendar day present in the log, with its first and last
// timestamps, so the time range picker only offers days that exist.
type LogDay struct {
	Date  string `json:"date"`  // 2026-12-13
	Label string `json:"label"` // Sun Dec 13
	First string `json:"first"` // 09:35
	Last  string `json:"last"`  // 23:55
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
	youResisted int64
	missCount   int64

	targets     map[string]*TargetData // lowercase name -> the mob of that name being fought now
	targetList  []*TargetData          // every mob fought, one entry per kill, oldest first
	healTargets map[string]*TargetData
	players     map[string]*PlayerData
	petOwners   map[string]string
	charmedMobs map[string]string
	charmSpells map[string]string       // charmed mob (lowercase) -> spell that charmed it
	logDays     map[string][2]time.Time // date -> first/last line seen, whatever the filter
	castTimes   map[string]time.Time    // "caster|spell" (lowercase) -> when they last began casting it
	procHits    map[string]int64        // "Proc: <spell>" -> hits
	lastDay     struct {
		y, d int
		m    time.Month
		key  string
	}
	lastCast      string // last spell you began casting/singing
	meleeSubTypes map[string]int64
	spellSubTypes map[string]int64
	dotSubTypes   map[string]int64
	damageHistory []DamageRecord

	benchmarks   []*Benchmark
	lastActivity time.Time
	filterStart  time.Time
	filterEnd    time.Time
	classifier   *EntityClassifier

	// enemies are names marked as enemies in the dashboard (lowercase ->
	// name as shown), saved in enemies.json so they stick between sessions.
	enemies map[string]string

	// tailStop is closed to stop the goroutine following the current log file.
	tailStop chan struct{}

	// checkpoints remember where each minute starts in the log file, so a
	// time range can jump straight to its start instead of rereading the
	// whole file. curOffset is the byte offset of the line being handled, or
	// -1 when it isn't known.
	checkpoints []logCheckpoint
	curOffset   int64

	// tailOffset is how far into the log lines have been handled, or -1 while
	// a file is first loading. Rereads stop there, so a line the tailer
	// hasn't reached yet isn't counted twice.
	tailOffset int64
	// viewOffset is where the dashboard's current totals begin: 0 for the
	// whole log, otherwise the first line of the live fight (or wherever Clear
	// or Start was pressed). stopOffset is where Stop was pressed. Rereads use
	// them to put the same view back.
	viewOffset int64
	stopOffset int64

	// parsing is set while the log is being reread; live updates pause
	// instead of queueing up behind it.
	parsing atomic.Bool

	// Encounters: every fight in the whole log, oldest first, and the one
	// being added to. encVersion changes whenever the list does, so the
	// dashboard knows to fetch it again.
	encounters []*Encounter
	curEnc     *Encounter
	encVersion int64
	live       bool // the line being handled was just written to the log

	loadouts loadoutStore

	lastYouCast time.Time // when you last began casting, for spotting summoned pets

	// Deaths, sessions and experience, covering the whole log like encounters.
	recap      []RecapLine // hits and heals on you in the last few seconds
	deaths     []*Death
	sessions   []*Session
	curSession *Session
	curSeg     *Segment
	level      int       // from the last "Welcome to level N"
	levelAt    time.Time // when that was
}

type logCheckpoint struct {
	at     time.Time
	offset int64
}

func NewStateManager(logPath, charName, petName string, port int, idleTimeoutSec int) (*State, error) {
	if charName == "" && logPath != "" {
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
		charmSpells:   make(map[string]string),
		castTimes:     make(map[string]time.Time),
		procHits:      make(map[string]int64),
		logDays:       make(map[string][2]time.Time),
		curOffset:     -1,
		meleeSubTypes: make(map[string]int64),
		spellSubTypes: make(map[string]int64),
		dotSubTypes:   make(map[string]int64),
		damageHistory: make([]DamageRecord, 0),
		benchmarks:    make([]*Benchmark, 0),
		classifier:    NewEntityClassifier(charName, nil),
		enemies:       make(map[string]string),
	}
	s.loadEnemies()
	s.classifier.enemies = s.enemyKeysUnsafe()
	s.loadLoadouts()

	s.loadBenchmarks()
	return s, nil
}

// Config is persisted to config.json so the last-used log file is remembered.
type Config struct {
	LogPath      string `json:"log_path"`
	CharName     string `json:"char_name"`
	SplitSeconds int    `json:"split_seconds,omitempty"` // encounter split gap
}

func LoadConfig() Config {
	var c Config
	data, err := os.ReadFile(dataPath("config.json"))
	if err != nil {
		return c
	}
	_ = json.Unmarshal(data, &c)
	return c
}

func (s *State) SaveConfig() error {
	s.mu.RLock()
	c := Config{LogPath: s.logPath, CharName: s.charName, SplitSeconds: int(s.idleTimeout / time.Second)}
	s.mu.RUnlock()
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(dataPath("config.json"), data, 0644)
}

const enemiesFile = "enemies.json"

func (s *State) loadEnemies() {
	data, err := os.ReadFile(dataPath(enemiesFile))
	if err != nil {
		return
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		slog.Error("Couldn't read enemies file", "path", dataPath(enemiesFile), "error", err)
		return
	}
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			s.enemies[strings.ToLower(n)] = n
		}
	}
}

func (s *State) saveEnemiesUnsafe() {
	data, _ := json.MarshalIndent(s.enemyNamesUnsafe(), "", "  ")
	if err := os.WriteFile(dataPath(enemiesFile), data, 0644); err != nil {
		slog.Error("Couldn't save enemies file", "path", dataPath(enemiesFile), "error", err)
	}
}

func (s *State) enemyKeysUnsafe() map[string]bool {
	keys := make(map[string]bool, len(s.enemies))
	for k := range s.enemies {
		keys[k] = true
	}
	return keys
}

func (s *State) enemyNamesUnsafe() []string {
	names := make([]string, 0, len(s.enemies))
	for _, n := range s.enemies {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	return names
}

// SetEnemy marks (or unmarks) a name as an enemy, saves the list, and
// rereads the log so past fights are counted the new way.
func (s *State) SetEnemy(name string, enemy bool) {
	name = cleanEntityName(name)
	if name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.ToLower(name)
	if enemy {
		if strings.EqualFold(name, s.charName) {
			return
		}
		s.enemies[key] = name
	} else {
		delete(s.enemies, key)
	}
	s.saveEnemiesUnsafe()
	s.reparseLogUnsafe(true)
}

// SetSplitGap changes how many quiet seconds end an encounter, and rebuilds
// the encounter list with it.
func (s *State) SetSplitGap(seconds int) error {
	if seconds < 1 || seconds > 600 {
		return fmt.Errorf("the split time should be between 1 and 600 seconds")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.idleTimeout = time.Duration(seconds) * time.Second
	// The list covers the whole log, so reread it all, then put back any
	// range being reviewed.
	fs, fe := s.filterStart, s.filterEnd
	s.filterStart, s.filterEnd = time.Time{}, time.Time{}
	s.reparseLogUnsafe(true)
	if !fs.IsZero() || !fe.IsZero() {
		s.filterStart, s.filterEnd = fs, fe
		s.reparseLogUnsafe(true)
	}
	return nil
}

func (s *State) IsFileLoaded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.logPath != ""
}

// LoadLog switches to a new log file: it parses the whole file up front, then
// follows it for new lines so Clear/Start can move into live mode.
func (s *State) LoadLog(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory", path)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.tailStop != nil {
		close(s.tailStop)
		s.tailStop = nil
	}

	s.logPath = path
	if extracted := extractCharName(path); extracted != "Player" {
		s.charName = extracted
	}
	s.filterStart = time.Time{}
	s.filterEnd = time.Time{}
	s.petName = ""
	s.logDays = make(map[string][2]time.Time)
	s.checkpoints = nil
	s.stopped = false
	s.viewOffset = 0
	s.tailOffset = -1

	offset := s.reparseLogUnsafe(false)
	s.tailOffset = offset

	stop := make(chan struct{})
	s.tailStop = stop
	go func() {
		if err := s.followLog(path, offset, stop); err != nil {
			slog.Error("Log tailing stopped", "path", path, "error", err)
		}
	}()
	return nil
}

// extractCharName reads "Ichur" from .../eqlog_Ichur_neriak.txt. Both / and
// \ count as folder separators, so Windows paths work on any system.
func extractCharName(path string) string {
	filename := path
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		filename = path[i+1:]
	}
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
	data, err := os.ReadFile(dataPath("benchmarks.json"))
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
	_ = os.WriteFile(dataPath("benchmarks.json"), data, 0644)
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
	_ = os.WriteFile(dataPath("benchmarks.json"), data, 0644)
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
	s.youResisted = 0
	s.procHits = make(map[string]int64)
	s.castTimes = make(map[string]time.Time)
	s.missCount = 0
	s.targets = make(map[string]*TargetData)
	s.targetList = nil
	s.healTargets = make(map[string]*TargetData)
	s.players = make(map[string]*PlayerData)
	if !preservePetOwners {
		s.petOwners = make(map[string]string)
		s.charmedMobs = make(map[string]string)
		s.charmSpells = make(map[string]string)
	}
	s.meleeSubTypes = make(map[string]int64)
	s.spellSubTypes = make(map[string]int64)
	s.dotSubTypes = make(map[string]int64)
	s.damageHistory = make([]DamageRecord, 0)
	s.classifier = NewEntityClassifier(s.charName, nil)
	s.classifier.enemies = s.enemyKeysUnsafe()
	for pet := range s.petOwners {
		s.classifier.roles[strings.ToLower(pet)] = RolePet
	}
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
	s.viewOffset = s.tailOffset
}

func (s *State) ManualStop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	s.endTime = time.Now()
	s.stopOffset = s.tailOffset
}

func (s *State) ClearEncounter() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetTrackingUnsafe(true)
	s.startTime = time.Now()
	s.viewOffset = s.tailOffset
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

// parsePickerTime reads a datetime-local value. Browsers send it with or
// without seconds; it's read in local time to match the log's timestamps.
func parsePickerTime(v string) (t time.Time, hasSeconds bool, err error) {
	v = strings.TrimSpace(v)
	if t, err := time.ParseInLocation("2006-01-02T15:04", v, time.Local); err == nil {
		return t, false, nil
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", v, time.Local); err == nil {
		return t, true, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.In(time.Local), true, nil
	}
	return time.Time{}, false, fmt.Errorf("can't read the time %q", v)
}

// SetTimeRange reparses the log keeping only lines between start and end.
// An empty value leaves that side open. A minute-precision end includes the
// whole minute, so 20:00 to 20:05 covers 20:05:59.
func (s *State) SetTimeRange(startTimeStr, endTimeStr string, mode string) error {
	var start, end time.Time
	if strings.TrimSpace(startTimeStr) != "" {
		t, _, err := parsePickerTime(startTimeStr)
		if err != nil {
			return err
		}
		start = t
	}
	if strings.TrimSpace(endTimeStr) != "" {
		t, hasSeconds, err := parsePickerTime(endTimeStr)
		if err != nil {
			return err
		}
		if !hasSeconds {
			t = t.Add(59 * time.Second)
		}
		end = t
	}
	if !start.IsZero() && !end.IsZero() && end.Before(start) {
		return fmt.Errorf("the end time is before the start time")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if mode != "" {
		s.mode = mode
	}
	s.filterStart = start
	s.filterEnd = end
	s.viewOffset = 0 // show the whole range, or the whole log
	s.stopped = false
	s.reparseLogUnsafe(true)
	return nil
}

// reparseLogUnsafe rebuilds all stats from the start of the log file and
// returns the byte offset just past the last complete line it read. The
// dashboard's totals still begin where they did before (see viewOffset), so
// rereading mid-fight keeps showing that fight.
func (s *State) reparseLogUnsafe(preservePetOwners bool) int64 {
	wholeLog := s.filterStart.IsZero() && s.filterEnd.IsZero()
	restoreView := wholeLog && s.viewOffset > 0
	restoreStop := wholeLog && s.stopped
	viewStart, stopEnd := s.startTime, s.endTime

	s.resetTrackingUnsafe(preservePetOwners)
	for pet := range s.petOwners {
		s.classifier.roles[strings.ToLower(pet)] = RolePet
	}
	s.started = true
	s.stopped = false

	// A read of the whole log rebuilds the encounter list from scratch.
	if s.trackingEncountersUnsafe() {
		s.resetEncountersUnsafe()
	}
	if s.logPath == "" {
		return 0
	}
	file, err := os.Open(s.logPath)
	if err != nil {
		slog.Error("Failed to open log file", "path", s.logPath, "error", err)
		return 0
	}
	defer file.Close()

	s.parsing.Store(true)
	defer s.parsing.Store(false)
	started := time.Now()

	// With a start time and a map of the file, begin at the minute just
	// before it. Otherwise read from the top and (re)build the map.
	var offset int64
	if !s.filterStart.IsZero() && len(s.checkpoints) > 0 {
		i := sort.Search(len(s.checkpoints), func(i int) bool { return s.checkpoints[i].at.After(s.filterStart) })
		if i > 0 {
			offset = s.checkpoints[i-1].offset
		}
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			offset = 0
			file.Seek(0, io.SeekStart)
		}
	} else if s.filterStart.IsZero() && s.filterEnd.IsZero() {
		s.checkpoints = s.checkpoints[:0]
	}
	recordCheckpoints := offset == 0 && s.filterStart.IsZero() && s.filterEnd.IsZero()

	reader := bufio.NewReaderSize(file, 1<<20)
	lineCount := 0
	for s.tailOffset < 0 || offset < s.tailOffset {
		if restoreView && offset >= s.viewOffset {
			s.resetTrackingUnsafe(true)
			s.startTime = viewStart
			restoreView = false
		}
		if restoreStop && !restoreView && offset >= s.stopOffset {
			s.stopped = true
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			// A trailing line without a newline is still being written;
			// the tailer will pick it up once it is complete.
			break
		}
		// The log is in time order, so stop once we're past the end time.
		if !s.filterEnd.IsZero() {
			if ts, _, ok := ParseLogLine(line); ok && !ts.IsZero() && ts.After(s.filterEnd) {
				break
			}
		}
		if recordCheckpoints {
			s.curOffset = offset
		}
		offset += int64(len(line))
		lineCount++
		s.handleLineUnsafe(line)
	}
	s.curOffset = -1
	if restoreView { // nothing logged since the view began
		s.resetTrackingUnsafe(true)
		s.startTime = viewStart
	}
	if restoreStop {
		s.stopped = true
		s.endTime = stopEnd
	}
	slog.Info("Parsed log file", "path", s.logPath, "lines_read", lineCount, "total_damage", s.totalDamage, "took", time.Since(started).Round(time.Millisecond))
	return offset
}

// resolveDamageSourceUnsafe maps a damage event to the party member who
// should get credit, and reports false when the attacker isn't in the party.
func (s *State) resolveDamageSourceUnsafe(event CombatEvent) (source, petName string, credited bool) {
	source = event.Source
	petName = event.PetName

	if charmer, isCharmed := s.charmedMobs[strings.ToLower(source)]; isCharmed {
		// The same mob shows up as "Froglok dar knight" at the start of a
		// line and "froglok dar knight" mid-line; keep one pet entry.
		display := source
		if lower := strings.ToLower(display); !strings.HasPrefix(lower, "a ") && !strings.HasPrefix(lower, "an ") {
			display = strings.ToUpper(display[:1]) + display[1:]
		}
		return charmer, display + " (Charmed)", true
	}

	if petName == "" && isPetSource(source, s.petName, s.petOwners) {
		petName = source
	}
	if petName != "" {
		if owner, ok := s.petOwners[petName]; ok && owner != "" {
			return owner, petName, true
		}
		if owner, ok := extractPetOwner(petName); ok && owner != "" {
			s.petOwners[petName] = owner
			return owner, petName, true
		}
		if s.petName != "" && strings.EqualFold(petName, s.petName) {
			return s.charName, petName, true
		}
		// Only guessed to be a pet from its name (e.g. "a ... skeleton");
		// without an owner it's treated like any other NPC.
		petName = ""
	}

	if strings.EqualFold(source, s.charName) || strings.EqualFold(source, "you") || s.classifier.IsPlayer(source) {
		return source, "", true
	}
	return source, "", false
}

// spellBaseName drops a trailing rank so "Allure VII" matches the wear-off
// message "Your Allure spell has worn off of ...".
func spellBaseName(spell string) string {
	spell = strings.TrimSpace(spell)
	if idx := strings.LastIndex(spell, " "); idx > 0 {
		rank := spell[idx+1:]
		if strings.Trim(rank, "IVXLC") == "" || strings.Trim(rank, "0123456789") == "" {
			return spell[:idx]
		}
	}
	return spell
}

// trackCharmUnsafe follows which spell charmed each pet and ends the charm
// when that spell (and only that spell) wears off. It doesn't depend on the
// charm spell's name, so any charm line (Allure, Beguile, a bard song, ...)
// works. Returns true if the line was fully handled.
func (s *State) trackCharmUnsafe(msg string) bool {
	for _, prefix := range []string{"You begin casting ", "You begin singing "} {
		if strings.HasPrefix(msg, prefix) {
			s.lastCast = spellBaseName(strings.TrimSuffix(strings.TrimPrefix(msg, prefix), "."))
			return true
		}
	}

	if strings.Contains(msg, "Your charm spell has worn off.") || strings.Contains(msg, "You lose control of your pet.") {
		s.charmedMobs = make(map[string]string)
		s.charmSpells = make(map[string]string)
		s.petName = ""
		return true
	}

	const wornOff = " spell has worn off of "
	if strings.HasPrefix(msg, "Your ") {
		if idx := strings.Index(msg, wornOff); idx > 0 {
			spell := spellBaseName(msg[len("Your "):idx])
			name := strings.ToLower(cleanEntityName(strings.TrimSuffix(msg[idx+len(wornOff):], ".")))
			charmSpell, charmed := s.charmSpells[name]
			// If we never saw what charmed it, we can't tell which
			// wear-off ends the charm, so leave it in place.
			if charmed && charmSpell != "" && strings.EqualFold(spell, charmSpell) {
				delete(s.charmedMobs, name)
				delete(s.charmSpells, name)
				if strings.EqualFold(s.petName, name) {
					s.petName = ""
				}
			}
			return true
		}
	}
	return false
}

// preferMidLineName keeps the spelling EQ uses mid-sentence: "corrupted wooly
// mammoth" rather than the capitalized "Corrupted wooly mammoth" it prints at
// the start of a line. Proper names are capitalized both ways.
func (s *State) preferMidLineName(t *TargetData, seen string) {
	if t.Name == seen || len(seen) == 0 || len(t.Name) == 0 {
		return
	}
	if seen[0] >= 'a' && seen[0] <= 'z' && t.Name[0] >= 'A' && t.Name[0] <= 'Z' {
		t.Name = seen
	}
}

// handleLineAt handles a line read live from the log at a known offset, so
// it extends the map of minutes used to jump to a time range.
func (s *State) handleLineAt(line string, offset int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.curOffset = offset
	s.live = true
	s.handleLineUnsafe(line)
	s.live = false
	s.curOffset = -1
	s.tailOffset = offset + int64(len(line))
}

// targetForUnsafe returns the row for the mob of this name being fought now,
// starting a new row if there isn't one or the last one of that name died.
func (s *State) targetForUnsafe(name string, timestamp time.Time) *TargetData {
	// Names differ only by the capital EQ adds at the start of a line
	// ("Corrupted wooly mammoth ..." vs "You slash corrupted wooly mammoth"),
	// so match them case-insensitively. Once a mob of that name has died, the
	// next hit on that name is a new mob and gets its own row.
	key := strings.ToLower(name)
	t, exists := s.targets[key]
	if !exists || t.IsDead {
		t = &TargetData{
			Name:      name,
			FirstSeen: timestamp,
			LastSeen:  timestamp,
		}
		s.targets[key] = t
		s.targetList = append(s.targetList, t)
	} else {
		s.preferMidLineName(t, name)
		if t.FirstSeen.IsZero() || timestamp.Before(t.FirstSeen) {
			t.FirstSeen = timestamp
		}
		if timestamp.After(t.LastSeen) {
			t.LastSeen = timestamp
		}
	}
	return t
}

// castRecentlyUnsafe reports whether caster began casting spell within the
// last 30 seconds. Spells you cast land within about 10 seconds (rain spells
// and songs included), so a hit outside that window came from a proc.
func (s *State) castRecentlyUnsafe(caster, spell string, at time.Time) bool {
	cast, ok := s.castTimes[strings.ToLower(caster)+"|"+strings.ToLower(spell)]
	return ok && !at.Before(cast) && at.Sub(cast) <= 30*time.Second
}

// trackCastUnsafe notes "You begin casting X." and "<Name> begins casting X."
// (or singing). It returns true when the line needs nothing more; other
// players' casts still go on to the classifier.
func (s *State) trackCastUnsafe(msg string, at time.Time) bool {
	if !strings.Contains(msg, " begin") {
		return false
	}
	for _, prefix := range []string{"You begin casting ", "You begin singing "} {
		if strings.HasPrefix(msg, prefix) {
			spell := spellBaseName(strings.TrimSuffix(strings.TrimPrefix(msg, prefix), "."))
			s.castTimes[strings.ToLower(s.charName)+"|"+strings.ToLower(spell)] = at
			s.lastYouCast = at
			return false // the charm tracker also wants this line
		}
	}
	for _, marker := range []string{" begins casting ", " begins singing "} {
		if idx := strings.Index(msg, marker); idx > 0 {
			caster := cleanEntityName(msg[:idx])
			spell := spellBaseName(strings.TrimSuffix(msg[idx+len(marker):], "."))
			s.castTimes[strings.ToLower(caster)+"|"+strings.ToLower(spell)] = at
			return false
		}
	}
	return false
}

// isPartyUnsafe reports whether name is you, a groupmate, or a pet of yours
// or a groupmate's (summoned, charmed, or "<Player>`s warder").
func (s *State) isPartyUnsafe(name string) bool {
	if name == "" {
		return false
	}
	lower := strings.ToLower(name)
	if lower == "you" || strings.EqualFold(name, s.charName) || s.charmedMobs[lower] != "" {
		return true
	}
	if _, ok := s.petOwners[name]; ok {
		return true
	}
	if owner, ok := extractPetOwner(name); ok {
		return s.classifier.IsPlayer(owner)
	}
	if s.petName != "" && strings.EqualFold(name, s.petName) {
		return true
	}
	return s.classifier.IsPlayer(name)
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

	if !timestamp.IsZero() && s.curOffset >= 0 {
		n := len(s.checkpoints)
		if n == 0 || timestamp.Truncate(time.Minute).After(s.checkpoints[n-1].at.Truncate(time.Minute)) {
			s.checkpoints = append(s.checkpoints, logCheckpoint{at: timestamp, offset: s.curOffset})
		}
	}

	if !timestamp.IsZero() {
		// Formatting the date every line is costly; most lines share a day.
		if y, m, d := timestamp.Date(); y != s.lastDay.y || m != s.lastDay.m || d != s.lastDay.d {
			s.lastDay.y, s.lastDay.m, s.lastDay.d = y, m, d
			s.lastDay.key = timestamp.Format("2006-01-02")
		}
		day := s.lastDay.key
		span, seen := s.logDays[day]
		if !seen || timestamp.Before(span[0]) {
			span[0] = timestamp
		}
		if timestamp.After(span[1]) {
			span[1] = timestamp
		}
		s.logDays[day] = span
	}

	if !s.filterStart.IsZero() && timestamp.Before(s.filterStart) {
		return
	}
	if !s.filterEnd.IsZero() && timestamp.After(s.filterEnd) {
		return
	}

	if s.trackingEncountersUnsafe() {
		s.trackSessionLineUnsafe(timestamp, msg)
		if s.trackDeathUnsafe(timestamp, msg) {
			return
		}
	}

	// Check for slain / death messages
	var slainTarget, killer string
	if !strings.Contains(msg, " slain ") {
		// not a death message
	} else if strings.HasPrefix(msg, "You have slain ") {
		slainTarget = strings.TrimSuffix(strings.TrimPrefix(msg, "You have slain "), "!")
		killer = s.charName
	} else if idx := strings.Index(msg, " has been slain by "); idx != -1 {
		slainTarget = msg[:idx]
		killer = strings.TrimSuffix(msg[idx+len(" has been slain by "):], "!")
	} else if idx := strings.Index(msg, " was slain by "); idx != -1 {
		slainTarget = msg[:idx]
		killer = strings.TrimSuffix(msg[idx+len(" was slain by "):], "!")
	}

	// Your charmed pet dying ends the charm.
	if slainTarget != "" {
		if key := strings.ToLower(cleanEntityName(slainTarget)); s.charmedMobs[key] != "" {
			delete(s.charmedMobs, key)
			delete(s.charmSpells, key)
			if strings.EqualFold(s.petName, key) {
				s.petName = ""
			}
			slainTarget = "" // not a kill
		}
	}

	// It's a kill only when someone on your side did it; "X has been slain
	// by Trakanon!" is one of yours (or another mob) dying, not a kill.
	if slainTarget != "" && s.isPartyUnsafe(cleanEntityName(killer)) {
		targetName := cleanEntityName(slainTarget)
		_, targetIsPet := extractPetOwner(targetName)
		if targetName != "" && !strings.EqualFold(targetName, "YOU") && !s.classifier.IsPlayer(targetName) && !targetIsPet {
			// Only mobs the party actually fought get a row; kills by others
			// of mobs we never touched would just be noise.
			if t, exists := s.targets[strings.ToLower(targetName)]; exists && !t.IsDead {
				s.noteKillUnsafe(timestamp, targetName)
				t.IsDead = true
				if timestamp.After(t.LastSeen) {
					t.LastSeen = timestamp
				}
				s.preferMidLineName(t, targetName)
			}
		}
	}

	if s.trackCastUnsafe(msg, timestamp) {
		return
	}
	// A summoned pet answers "Following you, Master." right after you cast
	// the summon. Others' pets say it too, so only count it just after a cast.
	if idx := strings.Index(msg, " says, 'Following you, Master.'"); idx > 0 && !s.lastYouCast.IsZero() && timestamp.Sub(s.lastYouCast) <= 15*time.Second {
		if pet := cleanEntityName(msg[:idx]); pet != "" && !strings.EqualFold(pet, s.charName) && s.enemies[strings.ToLower(pet)] == "" {
			s.petOwners[pet] = s.charName
			s.classifier.roles[strings.ToLower(pet)] = RolePet
		}
		return
	}
	if s.trackCharmUnsafe(msg) {
		return
	}

	event, matched := ParseCombatMessage(msg, s.charName, s.petName, s.classifier)
	if !matched {
		return
	}

	// One of your "... by <spell>" hits from a spell you haven't just cast
	// came from a proc. It's counted with melee, under its own name.
	// (Groupmates' hits stay as spells: their cast lines are often missing.)
	isProc := false
	if event.DamageType == "Spell" && event.Spell != "" && event.PetName == "" &&
		strings.EqualFold(event.Source, s.charName) && !s.castRecentlyUnsafe(event.Source, event.Spell, timestamp) {
		isProc = true
		event.DamageType = "Melee"
		event.SubType = "Proc: " + event.Spell
	}
	// Your own spell (or proc) landing on a mob, for its resist rate.
	yourSpellLanded := (event.DamageType == "Spell" && event.SubType != "Damage Shield" || isProc) &&
		strings.EqualFold(event.Source, s.charName)

	if event.DamageType == "Charm" {
		charmedName := cleanEntityName(event.Target)
		s.petName = charmedName
		s.charmedMobs[strings.ToLower(charmedName)] = s.normalizePlayerName(s.charName)
		s.charmSpells[strings.ToLower(charmedName)] = s.lastCast
		return
	}

	// Work out who in the party gets credit for outgoing damage. Anything
	// that isn't you, a groupmate, or a known pet is an NPC fighting
	// something else (mob vs mob, mob vs charmed pet) and is ignored.
	var source, petName string
	switch event.DamageType {
	case "Melee", "Spell", "DoT", "Pet":
		var credited bool
		source, petName, credited = s.resolveDamageSourceUnsafe(event)
		if !credited {
			return
		}
	}

	// Add the line to the encounter list (which covers the whole log, whatever
	// is being shown).
	switch event.DamageType {
	case "Melee", "Spell", "DoT", "Pet":
		if mob := cleanEntityName(event.Target); event.Amount > 0 && mob != "" && !strings.EqualFold(mob, "you") {
			yours := strings.EqualFold(source, s.charName)
			s.noteCombatUnsafe(timestamp, mob, true, yours, event.Amount)
			if yours {
				s.noteYourDamageUnsafe(timestamp, event.Amount, petName != "", hitLabel(event), mob)
			}
		}
	case "Incoming":
		mob := cleanEntityName(event.Source)
		if s.classifier.IsPlayer(mob) || strings.EqualFold(mob, "you") {
			mob = ""
		}
		if event.Amount > 0 {
			s.noteCombatUnsafe(timestamp, mob, false, false, event.Amount)
			if victim := cleanEntityName(event.Target); strings.EqualFold(victim, "you") || strings.EqualFold(victim, s.charName) {
				s.noteRecapUnsafe(timestamp, cleanEntityName(event.Source), event.Amount, false, msg)
			}
		}
	case "Healing":
		target := cleanEntityName(event.Target)
		self := strings.EqualFold(target, "himself") || strings.EqualFold(target, "herself") || strings.EqualFold(target, "itself") || strings.EqualFold(target, "self") || target == ""
		if strings.EqualFold(target, "you") || strings.EqualFold(target, s.charName) || (self && strings.EqualFold(event.Source, s.charName)) {
			s.noteRecapUnsafe(timestamp, cleanEntityName(event.Source), event.Amount, true, msg)
		}
	}

	if s.mode == "auto" {
		if !s.started || s.stopped {
			s.resetTrackingUnsafe(true)
			s.started = true
			s.stopped = false
			s.startTime = timestamp
			if s.live {
				s.viewOffset = s.curOffset
			}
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
		if event.SubType == "you_resisted" {
			s.youResisted++
		} else {
			s.resists++
			if name := cleanEntityName(event.Target); name != "" && !s.classifier.IsPlayer(name) {
				s.targetForUnsafe(name, timestamp).Resisted++
			}
		}
		return

	}

	if strings.EqualFold(event.SubType, "crit") || strings.EqualFold(event.SubType, "Critical") {
		s.criticals++
	}

	s.totalDamage += event.Amount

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

	// Subtype breakdown (keep "Critical" so it renders inside Melee, Spells, and DoTs dropdowns).
	// Pet damage has its own total and breakdown, so it's left out of these.
	subLower := strings.ToLower(event.SubType)
	if petName == "" && event.SubType != "" && subLower != "melee" && subLower != "spell" && subLower != "dot" && subLower != "incoming" && subLower != "heal" {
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

	if isProc {
		s.procHits[event.SubType]++
	}
	t := s.targetForUnsafe(cleanTarget, timestamp)
	if yourSpellLanded {
		t.SpellHits++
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
	// Newest first, the mob you're fighting now on top. Capped so a long
	// farming session doesn't flood the live updates.
	const maxTargetRows = 500
	targetsSlice := make([]*TargetData, 0, min(len(s.targetList), maxTargetRows))
	for i := len(s.targetList) - 1; i >= 0 && len(targetsSlice) < maxTargetRows; i-- {
		orig := s.targetList[i]
		t := *orig
		t.Duration = t.LastSeen.Sub(t.FirstSeen).Seconds() + 1 // timestamps are whole seconds
		t.DPS = float64(t.TotalDamage) / t.Duration
		targetsSlice = append(targetsSlice, &t)
	}
	sort.SliceStable(targetsSlice, func(i, j int) bool {
		if targetsSlice[i].IsDead != targetsSlice[j].IsDead {
			return !targetsSlice[i].IsDead
		}
		return false
	})

	// Build sorted Heal Targets slice
	healTargetsSlice := make([]*TargetData, 0, len(s.healTargets))
	for _, ht := range s.healTargets {
		healTargetsSlice = append(healTargetsSlice, ht)
	}
	// Ties broken by name, so rows don't swap places between updates.
	sort.Slice(healTargetsSlice, func(i, j int) bool {
		if healTargetsSlice[i].TotalDamage != healTargetsSlice[j].TotalDamage {
			return healTargetsSlice[i].TotalDamage > healTargetsSlice[j].TotalDamage
		}
		return healTargetsSlice[i].Name < healTargetsSlice[j].Name
	})
	if len(healTargetsSlice) > maxTargetRows {
		healTargetsSlice = healTargetsSlice[:maxTargetRows]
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
		if players[i].TotalDamage != players[j].TotalDamage {
			return players[i].TotalDamage > players[j].TotalDamage
		}
		if players[i].HealingDone != players[j].HealingDone {
			return players[i].HealingDone > players[j].HealingDone
		}
		return players[i].Name < players[j].Name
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
	if s.logPath == "" && len(s.damageHistory) == 0 && s.totalDamage == 0 && s.incomingDmg == 0 {
		status = "Empty"
	} else if s.stopped {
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

	currentLoadoutID := 0
	if l := s.currentLoadoutUnsafe(); l != nil {
		currentLoadoutID = l.ID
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
		ResistedByYou: s.youResisted,
		ProcHits:      maps.Clone(s.procHits),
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
		LogPath:       s.logPath,
		LogDays:       s.logDaysUnsafe(),
		Enemies:       s.enemyNamesUnsafe(),

		EncounterVersion: s.encVersion,
		EncounterCount:   len(s.encounters),
		SplitSeconds:     int(s.idleTimeout / time.Second),
		Loadouts:         s.loadoutsForSnapshotUnsafe(),
		CurrentLoadoutID: currentLoadoutID,
	}
}

func (s *State) logDaysUnsafe() []LogDay {
	days := make([]LogDay, 0, len(s.logDays))
	for date, span := range s.logDays {
		days = append(days, LogDay{
			Date:  date,
			Label: span[0].Format("Mon Jan 2"),
			First: span[0].Format("15:04"),
			Last:  span[1].Format("15:04"),
		})
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Date < days[j].Date })
	return days
}

// followLog reads lines appended to path after offset until stop is closed.
func (s *State) followLog(path string, offset int64, stop chan struct{}) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return err
	}

	reader := bufio.NewReader(file)
	partial := ""
	lineStart := offset
	for {
		select {
		case <-stop:
			return nil
		default:
		}

		chunk, err := reader.ReadString('\n')
		if len(chunk) > 0 {
			partial += chunk
			if strings.HasSuffix(partial, "\n") {
				s.handleLineAt(partial, lineStart)
				lineStart += int64(len(partial))
				partial = ""
			}
		}
		if err != nil {
			if err != io.EOF {
				return err
			}
			select {
			case <-stop:
				return nil
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
}
