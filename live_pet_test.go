package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func appendLog(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

func waitForDamage(t *testing.T, s *State, want int64) StateSnapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		snap := s.GetSnapshot()
		if snap.TotalDamage == want {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("total damage = %d, want %d", snap.TotalDamage, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// liveFight loads a log with an old fight, then starts a new one live in
// which the pet Karer isn't yet known to be yours.
func liveFight(t *testing.T) (*State, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "eqlog_Ichur_test.txt")
	appendLog(t, path,
		"[Sun Dec 13 20:00:00 2026] You slash a ghoul for 1000 points of damage.",
		"[Sun Dec 13 20:00:01 2026] Karer hits a ghoul for 500 points of damage.")
	s, err := NewStateManager("", "Ichur", "", 8080, 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.LoadLog(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(s.tailStop) })
	appendLog(t, path,
		"[Sun Dec 13 21:00:00 2026] You slash a rat for 10 points of damage.",
		"[Sun Dec 13 21:00:04 2026] Karer hits a rat for 40 points of damage.")
	waitForDamage(t, s, 50)
	return s, path
}

func petDamageOf(snap StateSnapshot, owner, pet string) int64 {
	for _, p := range snap.Players {
		if p.Name == owner && p.Pets[pet] != nil {
			return p.Pets[pet].TotalDamage
		}
	}
	return 0
}

func TestLinkPetKeepsLiveFight(t *testing.T) {
	s, path := liveFight(t)
	before := s.GetSnapshot()
	s.SetPetOwner("Karer", "Ichur")

	snap := s.GetSnapshot()
	if snap.TotalDamage != 50 || petDamageOf(snap, "Ichur", "Karer") != 40 {
		t.Fatalf("after linking: total %d, pet %d; want 50 and 40", snap.TotalDamage, petDamageOf(snap, "Ichur", "Karer"))
	}
	if snap.Duration != before.Duration {
		t.Errorf("fight duration changed from %v to %v", before.Duration, snap.Duration)
	}
	// The older fight is credited to you and your pet too.
	encs := s.Encounters("", 0, 10).Encounters
	if len(encs) != 2 || encs[1].YourDamage != 1500 || encs[0].YourDamage != 50 {
		t.Errorf("encounters weren't recredited: %+v", encs)
	}

	appendLog(t, path, "[Sun Dec 13 21:00:05 2026] Karer hits a rat for 60 points of damage.")
	snap = waitForDamage(t, s, 110)
	if got := petDamageOf(snap, "Ichur", "Karer"); got != 100 {
		t.Errorf("live pet damage = %d, want 100", got)
	}
}

func TestLinkPetAfterClear(t *testing.T) {
	s, path := liveFight(t)
	s.ClearEncounter()
	s.SetPetOwner("Karer", "Ichur")
	if got := s.GetSnapshot().TotalDamage; got != 0 {
		t.Fatalf("linking brought back %d cleared damage", got)
	}
	appendLog(t, path, "[Sun Dec 13 21:00:05 2026] Karer hits a rat for 60 points of damage.")
	waitForDamage(t, s, 60)
}

func TestLinkPetWhileStopped(t *testing.T) {
	s, path := liveFight(t)
	s.SetMode("manual")
	s.ManualStop()
	// Fighting on while stopped isn't counted, before or after linking.
	appendLog(t, path, "[Sun Dec 13 21:00:05 2026] Karer hits a rat for 60 points of damage.")
	time.Sleep(300 * time.Millisecond)
	s.SetPetOwner("Karer", "Ichur")
	snap := s.GetSnapshot()
	if snap.Status != "Stopped" || snap.TotalDamage != 50 {
		t.Errorf("got status %q, total %d; want Stopped, 50", snap.Status, snap.TotalDamage)
	}
}

func TestWholeLogStillShownOnRequest(t *testing.T) {
	s, _ := liveFight(t)
	if err := s.SetTimeRange("", "", ""); err != nil {
		t.Fatal(err)
	}
	if got := s.GetSnapshot().TotalDamage; got != 1550 {
		t.Errorf("whole log total = %d, want 1550", got)
	}
}

// Lines written but not yet tailed when the log is reread must count once.
func TestRereadDoesNotDoubleCount(t *testing.T) {
	s, path := liveFight(t)
	s.mu.Lock() // holds the tailer back so the line is still unread
	appendLog(t, path, "[Sun Dec 13 21:00:05 2026] Karer hits a rat for 60 points of damage.")
	s.petOwners["Karer"] = "Ichur"
	s.reparseLogUnsafe(true)
	s.mu.Unlock()
	time.Sleep(400 * time.Millisecond)
	waitForDamage(t, s, 110)
}
