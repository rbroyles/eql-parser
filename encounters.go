package main

import (
	"sort"
	"strings"
	"time"
)

// An Encounter is one stretch of continuous combat: it starts with the first
// damage dealt or taken and ends once there's been no combat for the split
// gap (the -idle-timeout, 7 seconds by default).
type Encounter struct {
	ID         int
	Start      time.Time
	End        time.Time // last combat line
	Active     float64   // seconds actually fighting (lulls over 3s count as 1s)
	Damage     int64     // everything the party did
	YourDamage int64     // you and your pets
	Incoming   int64
	Kills      int
	Deaths     []*Death
	Group      bool                     // someone besides you and your pets did damage
	Best10     float64                  // your best 10-second rolling DPS in it
	Best30     float64                  // your best 30-second rolling DPS in it
	Biggest    BiggestHit               // your biggest single hit in it
	mobs       map[string]*EncounterMob // lowercase name -> mob
	roll       []timedAmount            // your damage in the last 30s, for Best10/Best30
}

// EncounterMob is one mob name in an encounter (several same-named mobs share
// a line, with their kills counted).
type EncounterMob struct {
	Name   string `json:"name"`
	Damage int64  `json:"damage"`
	Kills  int    `json:"kills"`
}

// EncounterView is what the dashboard gets for each encounter.
type EncounterView struct {
	ID          int             `json:"id"`
	Name        string          `json:"name"` // main mob, e.g. "a sarnak janissary"
	OtherMobs   int             `json:"other_mobs"`
	Start       string          `json:"start"` // 2026-12-13T20:52:50, for reviewing it
	End         string          `json:"end"`
	Duration    float64         `json:"duration_seconds"`
	Active      float64         `json:"active_seconds"`
	Damage      int64           `json:"damage"`
	DPS         float64         `json:"dps"`
	YourDamage  int64           `json:"your_damage"`
	YourDPS     float64         `json:"your_dps"`
	Incoming    int64           `json:"incoming"`
	Kills       int             `json:"kills"`
	Mobs        []*EncounterMob `json:"mobs"`
	InProgress  bool            `json:"in_progress"`
	LoadoutID   int             `json:"loadout_id"`
	LoadoutName string          `json:"loadout"`
	Deaths      int             `json:"deaths"`
	Killer      string          `json:"killer"`
	Group       bool            `json:"group"`
	Best10      float64         `json:"best10"`
	Best30      float64         `json:"best30"`
	Biggest     *BiggestHit     `json:"biggest,omitempty"`
}

// Lulls longer than this don't count as fighting time.
const activeGap = 3 * time.Second

const encounterTimeFormat = "2006-01-02T15:04:05"

// trackingEncountersUnsafe is true when lines being handled should build the
// encounter list: a read of the whole log, or live lines while not reviewing
// a range. (A range review rereads only part of the log, and the list should
// still cover all of it.)
func (s *State) trackingEncountersUnsafe() bool {
	return s.filterStart.IsZero() && s.filterEnd.IsZero()
}

// noteCombatUnsafe adds one damage line to the current encounter, starting a
// new encounter if the last one has gone quiet. mob is the enemy involved
// (the target of outgoing damage, or whoever hit the party).
func (s *State) noteCombatUnsafe(at time.Time, mob string, outgoing bool, yours bool, amount int64) {
	if !s.trackingEncountersUnsafe() || at.IsZero() {
		return
	}
	enc := s.curEnc
	if enc == nil || at.Sub(enc.End) > s.idleTimeout || at.Before(enc.Start) {
		enc = &Encounter{
			ID:     len(s.encounters) + 1,
			Start:  at,
			End:    at,
			Active: 1,
			mobs:   make(map[string]*EncounterMob),
		}
		s.encounters = append(s.encounters, enc)
		s.curEnc = enc

		// Auto-Split: while following the log live, the dashboard's totals
		// restart with each new fight.
		if s.live && s.mode == "auto" {
			s.resetTrackingUnsafe(true)
			s.started = true
			s.stopped = false
			s.startTime = at
			s.viewOffset = s.curOffset
		}
	} else if gap := at.Sub(enc.End); gap > 0 {
		if gap <= activeGap {
			enc.Active += gap.Seconds()
		} else {
			enc.Active++
		}
	}
	if at.After(enc.End) {
		enc.End = at
	}

	if mob != "" {
		key := strings.ToLower(mob)
		m := enc.mobs[key]
		if m == nil {
			m = &EncounterMob{Name: mob}
			enc.mobs[key] = m
		} else if mob[0] >= 'a' && mob[0] <= 'z' && m.Name[0] >= 'A' && m.Name[0] <= 'Z' {
			m.Name = mob // prefer the mid-sentence spelling
		}
		if outgoing {
			m.Damage += amount
		}
	}
	if outgoing {
		enc.Damage += amount
		if yours {
			enc.YourDamage += amount
		} else {
			enc.Group = true
		}
	} else {
		enc.Incoming += amount
	}
	s.encVersion++
}

// noteKillUnsafe counts a death in the current encounter.
func (s *State) noteKillUnsafe(at time.Time, mob string) {
	if !s.trackingEncountersUnsafe() || s.curEnc == nil || at.Sub(s.curEnc.End) > s.idleTimeout {
		return
	}
	key := strings.ToLower(mob)
	m := s.curEnc.mobs[key]
	if m == nil {
		m = &EncounterMob{Name: mob}
		s.curEnc.mobs[key] = m
	}
	m.Kills++
	s.curEnc.Kills++
	if s.curSeg != nil {
		s.curSeg.Kills++
	}
	s.encVersion++
}

func (s *State) resetEncountersUnsafe() {
	s.encounters = nil
	s.curEnc = nil
	s.deaths = nil
	s.recap = nil
	s.sessions = nil
	s.curSession = nil
	s.curSeg = nil
	s.level = 0
	s.levelAt = time.Time{}
	s.encVersion++
}

func (s *State) encounterViewUnsafe(enc *Encounter, now time.Time) *EncounterView {
	mobs := make([]*EncounterMob, 0, len(enc.mobs))
	for _, m := range enc.mobs {
		c := *m
		mobs = append(mobs, &c)
	}
	sort.Slice(mobs, func(i, j int) bool {
		if mobs[i].Damage != mobs[j].Damage {
			return mobs[i].Damage > mobs[j].Damage
		}
		if mobs[i].Kills != mobs[j].Kills {
			return mobs[i].Kills > mobs[j].Kills
		}
		return mobs[i].Name < mobs[j].Name
	})
	name := "(no target)"
	if len(mobs) > 0 {
		name = mobs[0].Name
	}
	active := enc.Active
	if active < 1 {
		active = 1
	}
	lo := s.loadoutForUnsafe(enc.Start)
	v := &EncounterView{
		ID:         enc.ID,
		Name:       name,
		OtherMobs:  max(len(mobs)-1, 0),
		Start:      enc.Start.Format(encounterTimeFormat),
		End:        enc.End.Format(encounterTimeFormat),
		Duration:   enc.End.Sub(enc.Start).Seconds() + 1,
		Active:     active,
		Damage:     enc.Damage,
		DPS:        float64(enc.Damage) / active,
		YourDamage: enc.YourDamage,
		YourDPS:    float64(enc.YourDamage) / active,
		Incoming:   enc.Incoming,
		Kills:      enc.Kills,
		Mobs:       mobs,
		InProgress: s.live && enc == s.curEnc && now.Sub(enc.End) <= s.idleTimeout,
	}
	if lo != nil {
		v.LoadoutID = lo.ID
		v.LoadoutName = lo.Label()
	}
	v.Deaths = len(enc.Deaths)
	if v.Deaths > 0 {
		v.Killer = enc.Deaths[len(enc.Deaths)-1].Killer
	}
	v.Group = enc.Group
	v.Best10, v.Best30 = enc.Best10, enc.Best30
	if enc.Biggest.Amount > 0 {
		b := enc.Biggest
		v.Biggest = &b
	}
	return v
}

// EncounterPage is one page of the encounter list, newest first.
type EncounterPage struct {
	Total      int              `json:"total"` // matching the search
	All        int              `json:"all"`   // in the whole log
	Encounters []*EncounterView `json:"encounters"`
	Version    int64            `json:"version"`
}

// Encounters returns encounters whose mobs (or loadout) match query, newest
// first. An empty query matches everything.
func (s *State) Encounters(query string, offset, limit int) EncounterPage {
	s.mu.RLock()
	defer s.mu.RUnlock()

	q := strings.ToLower(strings.TrimSpace(query))
	now := time.Now()
	page := EncounterPage{All: len(s.encounters), Version: s.encVersion, Encounters: []*EncounterView{}}
	for i := len(s.encounters) - 1; i >= 0; i-- {
		enc := s.encounters[i]
		if q != "" && !s.encounterMatchesUnsafe(enc, q) {
			continue
		}
		if page.Total >= offset && len(page.Encounters) < limit {
			page.Encounters = append(page.Encounters, s.encounterViewUnsafe(enc, now))
		}
		page.Total++
	}
	return page
}

func (s *State) encounterMatchesUnsafe(enc *Encounter, q string) bool {
	for key := range enc.mobs {
		if strings.Contains(key, q) {
			return true
		}
	}
	if lo := s.loadoutForUnsafe(enc.Start); lo != nil && strings.Contains(strings.ToLower(lo.Label()), q) {
		return true
	}
	return false
}
