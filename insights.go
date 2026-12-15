package main

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- Deaths ----

// recapWindow is how far back a death recap looks.
const recapWindow = 15 * time.Second

// RecapLine is one hit on you, or heal on you, shortly before a death.
type RecapLine struct {
	At     string `json:"at"` // 20:17:45
	Source string `json:"source"`
	Amount int64  `json:"amount"`
	Heal   bool   `json:"heal"`
	Text   string `json:"text"` // the log line itself
	at     time.Time
}

// Death is one time you died, with what led up to it.
type Death struct {
	At       time.Time   `json:"-"`
	Time     string      `json:"time"`
	Killer   string      `json:"killer"`
	Taken    int64       `json:"taken"`  // damage taken in the recap window
	Healed   int64       `json:"healed"` // healing received in the recap window
	BySource []SourceSum `json:"by_source"`
	Lines    []RecapLine `json:"lines"`
	enc      *Encounter
}

// SourceSum is damage taken from one attacker in a recap.
type SourceSum struct {
	Source string `json:"source"`
	Amount int64  `json:"amount"`
	Hits   int    `json:"hits"`
}

// noteRecapUnsafe remembers a hit on you or heal on you for death recaps.
func (s *State) noteRecapUnsafe(at time.Time, source string, amount int64, heal bool, text string) {
	s.recap = append(s.recap, RecapLine{At: at.Format("15:04:05"), Source: source, Amount: amount, Heal: heal, Text: text, at: at})
	// Keep only what a recap could need.
	cut := 0
	for cut < len(s.recap) && at.Sub(s.recap[cut].at) > recapWindow {
		cut++
	}
	if cut > 0 {
		s.recap = append(s.recap[:0], s.recap[cut:]...)
	}
}

// trackDeathUnsafe spots your deaths: "You have been knocked unconscious!",
// "You died." and "You have been slain by X!" arrive together, so lines
// within a few seconds of each other are one death.
func (s *State) trackDeathUnsafe(at time.Time, msg string) bool {
	killer := ""
	switch {
	case msg == "You have been knocked unconscious!" || msg == "You died.":
	case strings.HasPrefix(msg, "You have been slain by "):
		killer = cleanEntityName(strings.TrimSuffix(strings.TrimPrefix(msg, "You have been slain by "), "!"))
	default:
		return false
	}
	if n := len(s.deaths); n > 0 && at.Sub(s.deaths[n-1].At) <= 5*time.Second {
		if killer != "" {
			s.deaths[n-1].Killer = killer
		}
		return true
	}

	d := &Death{At: at, Time: at.Format(encounterTimeFormat), Killer: killer}
	bySource := map[string]*SourceSum{}
	var lastHitter string
	for _, l := range s.recap {
		if at.Sub(l.at) > recapWindow || l.at.After(at) {
			continue
		}
		d.Lines = append(d.Lines, l)
		if l.Heal {
			d.Healed += l.Amount
			continue
		}
		d.Taken += l.Amount
		src := l.Source
		if src == "" {
			src = "(unknown)"
		}
		if bySource[src] == nil {
			bySource[src] = &SourceSum{Source: src}
		}
		bySource[src].Amount += l.Amount
		bySource[src].Hits++
		lastHitter = src
	}
	for _, v := range bySource {
		d.BySource = append(d.BySource, *v)
	}
	sort.Slice(d.BySource, func(i, j int) bool { return d.BySource[i].Amount > d.BySource[j].Amount })
	if d.Killer == "" {
		d.Killer = lastHitter
	}
	s.deaths = append(s.deaths, d)
	if enc := s.curEnc; enc != nil && at.Sub(enc.End) <= s.idleTimeout {
		d.enc = enc
		enc.Deaths = append(enc.Deaths, d)
	}
	if s.curSeg != nil {
		s.curSeg.Deaths++
	}
	s.encVersion++
	return true
}

// DeathsForEncounter returns the deaths in the encounter starting at start.
func (s *State) DeathsForEncounter(start string) []*Death {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, enc := range s.encounters {
		if enc.Start.Format(encounterTimeFormat) == start {
			return enc.Deaths
		}
	}
	return nil
}

// ---- Sessions and experience ----

// A Session is a stretch of play: it starts at login or after 30 minutes of
// nothing in the log. It's split into segments at each zone change.
type Session struct {
	Start    time.Time
	End      time.Time
	Segments []*Segment
}

// A Segment is time spent in one zone within a session.
type Segment struct {
	Zone         string
	Start        time.Time
	End          time.Time
	LevelStart   int
	LevelEnd     int
	XP           float64 // % of a level, summed
	XPGains      int     // experience messages with a %
	XPUnmeasured int     // experience messages without a %
	Kills        int
	Deaths       int
}

const sessionGap = 30 * time.Minute

var xpPercent = regexp.MustCompile(`\(([0-9.]+)%\)`)

// trackSessionLineUnsafe follows logins, zones, levels and experience.
func (s *State) trackSessionLineUnsafe(at time.Time, msg string) {
	if at.IsZero() {
		return
	}
	login := strings.HasPrefix(msg, "Welcome to EverQuest")
	if s.curSession == nil || login || at.Sub(s.curSession.End) > sessionGap {
		zone := ""
		if s.curSeg != nil && !login && at.Sub(s.curSession.End) <= sessionGap {
			zone = s.curSeg.Zone
		}
		s.curSession = &Session{Start: at, End: at}
		s.sessions = append(s.sessions, s.curSession)
		s.startSegmentUnsafe(at, zone)
	}
	s.curSession.End = at
	s.curSeg.End = at

	switch {
	case strings.HasPrefix(msg, "You have entered ") && strings.HasSuffix(msg, "."):
		zone := strings.TrimSuffix(strings.TrimPrefix(msg, "You have entered "), ".")
		if s.curSeg.Zone == "" && s.curSeg.XPGains == 0 && s.curSeg.Kills == 0 {
			s.curSeg.Zone = zone // first zone of the session
		} else if zone != s.curSeg.Zone {
			s.startSegmentUnsafe(at, zone)
		}
	case strings.HasPrefix(msg, "You have gained a level! Welcome to level "):
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(msg, "You have gained a level! Welcome to level "), "!")); err == nil {
			s.level = n
			s.levelAt = at
			if s.curSeg.LevelStart == 0 {
				s.curSeg.LevelStart = n - 1
			}
			s.curSeg.LevelEnd = n
		}
	case strings.HasPrefix(msg, "You gain ") && strings.Contains(msg, "experience"):
		if m := xpPercent.FindStringSubmatch(msg); m != nil {
			if pct, err := strconv.ParseFloat(m[1], 64); err == nil {
				s.curSeg.XP += pct
				s.curSeg.XPGains++
				return
			}
		}
		s.curSeg.XPUnmeasured++
	}
}

func (s *State) startSegmentUnsafe(at time.Time, zone string) {
	lvl := s.levelAtUnsafe(at)
	s.curSeg = &Segment{Zone: zone, Start: at, End: at, LevelStart: lvl, LevelEnd: lvl}
	s.curSession.Segments = append(s.curSession.Segments, s.curSeg)
}

// levelAtUnsafe is your level at a time: the last "Welcome to level N" seen,
// unless a loadout with a level was put on after it.
func (s *State) levelAtUnsafe(at time.Time) int {
	lvl := s.level
	tl := s.loadouts.Timeline
	i := sort.Search(len(tl), func(i int) bool { return tl[i].At.After(at) })
	if i > 0 && tl[i-1].At.After(s.levelAt) {
		if lo := s.loadoutByIDUnsafe(tl[i-1].LoadoutID); lo != nil && lo.Level > 0 {
			lvl = lo.Level
		}
	}
	return lvl
}

// SegmentView and SessionView are what the dashboard gets.
type SegmentView struct {
	Zone         string  `json:"zone"`
	Start        string  `json:"start"`
	End          string  `json:"end"`
	Hours        float64 `json:"hours"`
	LevelStart   int     `json:"level_start"`
	LevelEnd     int     `json:"level_end"`
	XP           float64 `json:"xp"`
	XPPerHour    float64 `json:"xp_per_hour"`
	XPGains      int     `json:"xp_gains"`
	XPUnmeasured int     `json:"xp_unmeasured"`
	Kills        int     `json:"kills"`
	KillsPerHour float64 `json:"kills_per_hour"`
	Deaths       int     `json:"deaths"`
	Loadout      string  `json:"loadout"`
}

type SessionView struct {
	SegmentView
	Zones    []string       `json:"zones"`
	Segments []*SegmentView `json:"segments"`
}

func perHour(v float64, hours float64) float64 {
	if hours < 1.0/60 {
		return 0
	}
	return v / hours
}

func (s *State) segmentViewUnsafe(seg *Segment) *SegmentView {
	hours := seg.End.Sub(seg.Start).Hours()
	v := &SegmentView{
		Zone: seg.Zone, Start: seg.Start.Format(encounterTimeFormat), End: seg.End.Format(encounterTimeFormat),
		Hours: hours, LevelStart: seg.LevelStart, LevelEnd: seg.LevelEnd,
		XP: seg.XP, XPPerHour: perHour(seg.XP, hours), XPGains: seg.XPGains, XPUnmeasured: seg.XPUnmeasured,
		Kills: seg.Kills, KillsPerHour: perHour(float64(seg.Kills), hours), Deaths: seg.Deaths,
	}
	// The loadout most of its fights were tagged with.
	counts := map[string]int{}
	best := ""
	for _, enc := range s.encounters {
		if enc.Start.Before(seg.Start) || enc.Start.After(seg.End) {
			continue
		}
		if lo := s.loadoutForUnsafe(enc.Start); lo != nil {
			label := lo.Label()
			counts[label]++
			if counts[label] > counts[best] {
				best = label
			}
		}
	}
	v.Loadout = best
	return v
}

// Sessions lists play sessions, newest first, each with its zone segments.
func (s *State) Sessions() []*SessionView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []*SessionView{}
	for i := len(s.sessions) - 1; i >= 0; i-- {
		sess := s.sessions[i]
		sv := &SessionView{}
		total := &Segment{Start: sess.Start, End: sess.End}
		zones := []string{}
		// Skip zone stops with nothing in them (passing through), and merge
		// back-to-back visits to the same zone.
		var merged []*Segment
		for _, seg := range sess.Segments {
			if seg.XPGains == 0 && seg.XPUnmeasured == 0 && seg.Kills == 0 && seg.Deaths == 0 {
				continue
			}
			if n := len(merged); n > 0 && merged[n-1].Zone == seg.Zone {
				m := merged[n-1]
				m.End = seg.End
				m.XP += seg.XP
				m.XPGains += seg.XPGains
				m.XPUnmeasured += seg.XPUnmeasured
				m.Kills += seg.Kills
				m.Deaths += seg.Deaths
				m.LevelEnd = max(m.LevelEnd, seg.LevelEnd)
				continue
			}
			c := *seg
			merged = append(merged, &c)
		}
		for _, seg := range merged {
			sv.Segments = append(sv.Segments, s.segmentViewUnsafe(seg))
			total.XP += seg.XP
			total.XPGains += seg.XPGains
			total.XPUnmeasured += seg.XPUnmeasured
			total.Kills += seg.Kills
			total.Deaths += seg.Deaths
			if seg.Zone != "" && (len(zones) == 0 || zones[len(zones)-1] != seg.Zone) {
				zones = append(zones, seg.Zone)
			}
			if total.LevelStart == 0 || (seg.LevelStart > 0 && seg.LevelStart < total.LevelStart) {
				total.LevelStart = seg.LevelStart
			}
			total.LevelEnd = max(total.LevelEnd, seg.LevelEnd)
		}
		if len(sv.Segments) == 0 {
			continue // logged in and out without doing anything
		}
		sv.SegmentView = *s.segmentViewUnsafe(total)
		sv.Zones = zones
		out = append(out, sv)
	}
	return out
}

// ---- Personal bests ----

type timedAmount struct {
	at     time.Time
	amount int64
}

// BiggestHit is your largest single hit in an encounter.
type BiggestHit struct {
	Amount int64  `json:"amount"`
	Label  string `json:"label"` // "Critical Double Bow Shot", "Frost Storm (Critical)"
	Target string `json:"target"`
	At     string `json:"at"`
}

// noteYourDamageUnsafe tracks your rolling 10s/30s DPS (you and your pets)
// and your biggest hit (you alone) in the current encounter.
func (s *State) noteYourDamageUnsafe(at time.Time, amount int64, byPet bool, label, target string) {
	enc := s.curEnc
	if enc == nil || !s.trackingEncountersUnsafe() {
		return
	}
	enc.roll = append(enc.roll, timedAmount{at, amount})
	cut := 0
	for cut < len(enc.roll) && at.Sub(enc.roll[cut].at) >= 30*time.Second {
		cut++
	}
	enc.roll = enc.roll[cut:]
	var sum10, sum30 int64
	for _, r := range enc.roll {
		sum30 += r.amount
		if at.Sub(r.at) < 10*time.Second {
			sum10 += r.amount
		}
	}
	enc.Best10 = max(enc.Best10, float64(sum10)/10)
	enc.Best30 = max(enc.Best30, float64(sum30)/30)
	if !byPet && amount > enc.Biggest.Amount {
		enc.Biggest = BiggestHit{Amount: amount, Label: label, Target: target, At: at.Format("15:04:05")}
	}
}

// hitLabel names a hit for the biggest-hit record.
func hitLabel(event CombatEvent) string {
	sub := event.SubType
	lower := strings.ToLower(sub)
	if strings.HasPrefix(sub, "Proc: ") {
		return sub[len("Proc: "):] + " (proc)"
	}
	if event.Spell != "" {
		if lower != "" && lower != "spell" {
			return event.Spell + " (" + sub + ")"
		}
		return event.Spell
	}
	if lower == "" || lower == "melee" {
		return event.DamageType
	}
	if lower == "crit" {
		sub = "Critical"
	}
	return sub
}

// Record is one personal best, with the fight it came from.
type Record struct {
	Value    float64     `json:"value"`
	Hit      *BiggestHit `json:"hit,omitempty"`
	EncStart string      `json:"enc_start"`
	EncEnd   string      `json:"enc_end"`
	EncName  string      `json:"enc_name"`
}

// BestsRow is the personal bests for one loadout, solo and in a group.
type BestsRow struct {
	LoadoutID int    `json:"loadout_id"`
	Loadout   string `json:"loadout"`
	Solo      Bests  `json:"solo"`
	Group     Bests  `json:"group"`
}

type Bests struct {
	DPS10  *Record `json:"dps10,omitempty"`
	DPS30  *Record `json:"dps30,omitempty"`
	Hit    *Record `json:"hit,omitempty"`
	Fights int     `json:"fights"`
}

// PersonalBests lists your bests per loadout (fights with no loadout last).
func (s *State) PersonalBests() []*BestsRow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows := map[int]*BestsRow{}
	now := time.Now()
	for _, enc := range s.encounters {
		if enc.YourDamage == 0 {
			continue
		}
		id, label := 0, "No loadout"
		if lo := s.loadoutForUnsafe(enc.Start); lo != nil {
			id, label = lo.ID, lo.Label()
		}
		row := rows[id]
		if row == nil {
			row = &BestsRow{LoadoutID: id, Loadout: label}
			rows[id] = row
		}
		b := &row.Solo
		if enc.Group {
			b = &row.Group
		}
		b.Fights++
		view := s.encounterViewUnsafe(enc, now)
		rec := func(v float64) *Record {
			return &Record{Value: v, EncStart: view.Start, EncEnd: view.End, EncName: view.Name}
		}
		if b.DPS10 == nil || enc.Best10 > b.DPS10.Value {
			b.DPS10 = rec(enc.Best10)
		}
		if b.DPS30 == nil || enc.Best30 > b.DPS30.Value {
			b.DPS30 = rec(enc.Best30)
		}
		if enc.Biggest.Amount > 0 && (b.Hit == nil || float64(enc.Biggest.Amount) > b.Hit.Value) {
			r := rec(float64(enc.Biggest.Amount))
			hit := enc.Biggest
			r.Hit = &hit
			b.Hit = r
		}
	}
	out := make([]*BestsRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].LoadoutID == 0) != (out[j].LoadoutID == 0) {
			return out[j].LoadoutID == 0
		}
		return out[i].Loadout < out[j].Loadout
	})
	return out
}
