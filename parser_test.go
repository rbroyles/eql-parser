package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestParserWithMultiplayerLog(t *testing.T) {
	file, err := os.Open("testFiles/multiplayerParse.txt")
	if err != nil {
		t.Fatalf("Failed to open multiplayerParse.txt: %v", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	state, err := NewStateManager("multiplayerParse.txt", "Ichur", "", 8080, 7)
	if err != nil {
		t.Fatalf("Failed to create state manager: %v", err)
	}

	parsedEvents := 0
	for scanner.Scan() {
		line := scanner.Text()
		_, msg, ok := ParseLogLine(line)
		if !ok {
			continue
		}
		if _, matched := ParseCombatMessage(msg, "Ichur", ""); matched {
			parsedEvents++
		}
		state.HandleLine(line + "\n")
	}

	snap := state.GetSnapshot()
	if snap.TotalDamage <= 0 {
		t.Errorf("Expected positive total damage for multiplayerParse.txt, got %d", snap.TotalDamage)
	}
	if parsedEvents == 0 {
		t.Errorf("Expected parsed events from multiplayerParse.txt, got 0")
	}
}

func TestParseCombatMessage_MagicDamage(t *testing.T) {
	msg := "You hit a desert tarantula for 175 points of magic damage by Drain Spirit X."
	event, matched := ParseCombatMessage(msg, "Ichur", "")
	if !matched {
		t.Fatalf("Expected combat message to match, but got false")
	}

	if event.DamageType != "Spell" {
		t.Errorf("Expected DamageType 'Spell', got '%s'", event.DamageType)
	}
	if event.Target != "a desert tarantula" {
		t.Errorf("Expected Target 'a desert tarantula', got '%s'", event.Target)
	}
	if event.Amount != 175 {
		t.Errorf("Expected Amount 175, got %d", event.Amount)
	}
	if event.Source != "Ichur" {
		t.Errorf("Expected Source 'Ichur', got '%s'", event.Source)
	}
}

func TestParseCombatMessage_Scenarios(t *testing.T) {
	tests := []struct {
		name       string
		msg        string
		charName   string
		petName    string
		wantMatch  bool
		wantType   string
		wantTarget string
		wantAmount int64
	}{
		{
			name:       "Magic Damage Spell",
			msg:        "You hit a desert tarantula for 175 points of magic damage by Drain Spirit X.",
			charName:   "Ichur",
			wantMatch:  true,
			wantType:   "Spell",
			wantTarget: "a desert tarantula",
			wantAmount: 175,
		},
		{
			name:       "Melee Outgoing",
			msg:        "You slash a fire giant warrior for 87 points of damage.",
			charName:   "Ichur",
			wantMatch:  true,
			wantType:   "Melee",
			wantTarget: "a fire giant warrior",
			wantAmount: 87,
		},
		{
			name:       "Incoming Damage",
			msg:        "A fire giant warrior hits YOU for 192 points of damage.",
			charName:   "Ichur",
			wantMatch:  true,
			wantType:   "Incoming",
			wantTarget: "YOU",
			wantAmount: 192,
		},
		{
			name:       "Healing",
			msg:        "You healed Ichur for 112 hit points.",
			charName:   "Ichur",
			wantMatch:  true,
			wantType:   "Healing",
			wantTarget: "Ichur",
			wantAmount: 112,
		},
		{
			name:       "Resist",
			msg:        "You resist a fire giant wizard's Immobilize!",
			charName:   "Ichur",
			wantMatch:  true,
			wantType:   "Resist",
			wantAmount: 0,
		},
		{
			name:       "Charm",
			msg:        "Bzzazzt has been charmed.",
			charName:   "Ichur",
			wantMatch:  true,
			wantType:   "Charm",
			wantTarget: "Bzzazzt",
		},
		{
			name:       "DoT with Source",
			msg:        "High Priest M`kari has taken 196 damage from Drifting Death by Sauno.",
			charName:   "Ichur",
			wantMatch:  true,
			wantType:   "DoT",
			wantTarget: "High Priest M`kari",
			wantAmount: 196,
		},
		{
			name:       "Healing Parenthetical",
			msg:        "Vibeker healed itself for 0 (4) hit points by Blessing of the Knight.",
			charName:   "Ichur",
			wantMatch:  true,
			wantType:   "Healing",
			wantAmount: 4,
		},
		{
			name:       "Pet Attack",
			msg:        "A loathling lich slices Coercer T`vala for 125 points of damage.",
			charName:   "Ichur",
			wantMatch:  true,
			wantType:   "Melee",
			wantAmount: 125,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event, matched := ParseCombatMessage(tt.msg, tt.charName, tt.petName)
			if matched != tt.wantMatch {
				t.Fatalf("ParseCombatMessage() matched = %v, want %v", matched, tt.wantMatch)
			}
			if !matched {
				return
			}
			if event.DamageType != tt.wantType {
				t.Errorf("DamageType = %v, want %v", event.DamageType, tt.wantType)
			}
			if tt.wantTarget != "" && event.Target != tt.wantTarget {
				t.Errorf("Target = %v, want %v", event.Target, tt.wantTarget)
			}
			if tt.wantAmount != 0 && event.Amount != tt.wantAmount {
				t.Errorf("Amount = %v, want %v", event.Amount, tt.wantAmount)
			}
		})
	}
}

func TestNPCHealIgnored(t *testing.T) {
	ec := NewEntityClassifier("Ichur", nil)
	msg := "High Priest M`kari healed himself for 630 hit points by Superior Healing."
	_, matched := ParseCombatMessage(msg, "Ichur", "", ec)
	if matched {
		t.Errorf("Expected NPC heal to be ignored/unmatched, but got matched")
	}
}

func TestTargetRollingAndOrdering(t *testing.T) {
	state, err := NewStateManager("", "Ichur", "", 8080, 7)
	if err != nil {
		t.Fatalf("Failed to create state manager: %v", err)
	}

	// Feed 25 different targets and slay some of them
	for i := 1; i <= 25; i++ {
		line := fmt.Sprintf("[Fri Sep 11 21:35:%02d 2026] You hit target_%d for 100 points of damage.", i%60, i)
		state.HandleLine(line)
	}

	// Slay target_5 and target_10
	state.HandleLine("[Fri Sep 11 21:36:00 2026] You have slain target_5!")
	state.HandleLine("[Fri Sep 11 21:36:01 2026] You have slain target_10!")

	snap := state.GetSnapshot()
	if len(snap.Targets) != 25 {
		t.Errorf("Expected all 25 targets, got %d", len(snap.Targets))
	}

	// Verify that dead targets are at the bottom of the list
	seenDead := false
	for _, target := range snap.Targets {
		if target.IsDead {
			seenDead = true
		} else {
			if seenDead {
				t.Errorf("Alive target %s appeared after dead targets in list", target.Name)
			}
		}
	}
}

func TestExtractPetOwner(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantOwner string
		wantOk    bool
	}{
		{"Ichur warder", "Ichur's warder", "Ichur", true},
		{"Ichur backtick warder", "Ichur`s warder", "Ichur", true},
		{"Bob pet", "Bob's pet", "Bob", true},
		{"Not a pet", "Ichur's sword", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner, ok := extractPetOwner(tt.input)
			if ok != tt.wantOk || owner != tt.wantOwner {
				t.Errorf("extractPetOwner(%q) = (%q, %v), want (%q, %v)", tt.input, owner, ok, tt.wantOwner, tt.wantOk)
			}
		})
	}
}

func TestAutoDetectPetOwnerState(t *testing.T) {
	state, err := NewStateManager("", "OtherChar", "", 8080, 7)
	if err != nil {
		t.Fatalf("Failed to create state manager: %v", err)
	}

	state.HandleLine("[Fri Sep 11 21:35:00 2026] Ichur's warder hits a fire giant warrior for 150 points of damage.")

	snap := state.GetSnapshot()
	if snap.PetDamage != 150 {
		t.Errorf("Expected PetDamage 150, got %d", snap.PetDamage)
	}
	foundIchur := false
	var ichurPlayer *PlayerData
	for _, p := range snap.Players {
		if p.Name == "Ichur" {
			foundIchur = true
			ichurPlayer = p
			break
		}
	}
	if !foundIchur {
		t.Errorf("Expected player 'Ichur' to be registered as pet owner")
	} else if ichurPlayer.PetDamage != 150 {
		t.Errorf("Expected Ichur PetDamage 150, got %d", ichurPlayer.PetDamage)
	}
}

func TestIncomingSpellDamage(t *testing.T) {
	msg := "A fire giant wizard hit YOU for 300 points of fire damage by Fireball."
	event, matched := ParseCombatMessage(msg, "Ichur", "")
	if !matched {
		t.Fatalf("Expected combat message to match")
	}
	if event.DamageType != "Incoming" {
		t.Errorf("Expected DamageType 'Incoming', got '%s'", event.DamageType)
	}
	if event.Target != "YOU" {
		t.Errorf("Expected Target 'YOU', got '%s'", event.Target)
	}
	if event.Amount != 300 {
		t.Errorf("Expected Amount 300, got %d", event.Amount)
	}
}

func TestMobAttackingPet(t *testing.T) {
	state, err := NewStateManager("", "OtherChar", "", 8080, 7)
	if err != nil {
		t.Fatalf("Failed to create state manager: %v", err)
	}

	state.HandleLine("[Fri Sep 11 21:35:00 2026] A fire giant warrior hits Ichur's warder for 100 points of damage.")

	snap := state.GetSnapshot()
	if snap.IncomingDmg != 100 {
		t.Errorf("Expected IncomingDmg 100, got %d", snap.IncomingDmg)
	}
	for _, target := range snap.Targets {
		if target.Name == "Ichur's warder" {
			t.Errorf("Expected pet 'Ichur's warder' to NOT be in encounter targets")
		}
	}
}

func TestCombatSubTypes(t *testing.T) {
	tests := []struct {
		msg     string
		wantSub string
	}{
		{"You slash a spinereef seahorse for 96 points of damage. (Strikethrough)", "Strikethrough"},
		{"You pierce a spinereef seahorse for 174 points of damage. (Finishing Blow)", "Finishing Blow"},
		{"You shoot a stingtooth piranha for 444 points of damage. (Double Bow Shot)", "Double Bow Shot"},
		{"You slash a stingtooth piranha for 96 points of damage. (Riposte)", "Riposte"},
		{"Ichur`s warder slashes a stingtooth piranha for 33 points of damage. (Flurry)", "Flurry"},
		{"You frenzy on Coralyn Kelpmaiden for 65 points of damage. (Riposte Strikethrough)", "Riposte Strikethrough"},
	}

	for _, tt := range tests {
		event, matched := ParseCombatMessage(tt.msg, "Ichur", "")
		if !matched {
			t.Fatalf("Expected message to match: %s", tt.msg)
		}
		if event.SubType != tt.wantSub {
			t.Errorf("For %q, expected SubType %q, got %q", tt.msg, tt.wantSub, event.SubType)
		}
	}
}

func TestTargetNameCaseMerged(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.HandleLine("[Sun Dec 13 20:52:56 2026] You slash corrupted wooly mammoth for 96 points of damage.")
	state.HandleLine("[Sun Dec 13 20:52:57 2026] Corrupted wooly mammoth is pierced by YOUR thorns for 8 points of non-melee damage.")
	state.HandleLine("[Sun Dec 13 20:53:00 2026] You have slain corrupted wooly mammoth!")

	snap := state.GetSnapshot()
	if len(snap.Targets) != 1 {
		t.Fatalf("Expected one mammoth row, got %d", len(snap.Targets))
	}
	m := snap.Targets[0]
	if m.Name != "corrupted wooly mammoth" || !m.IsDead || m.TotalDamage != 104 {
		t.Errorf("Got %q dead=%v damage=%d, want corrupted wooly mammoth dead=true damage=104", m.Name, m.IsDead, m.TotalDamage)
	}
	if m.DPS != 104.0/5 {
		t.Errorf("Expected DPS %.1f over 5s, got %.1f", 104.0/5, m.DPS)
	}
}

func TestTargetEachKillIsItsOwnRow(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.HandleLine("[Sun Dec 13 12:01:30 2026] You slash judicator of Di`Zok for 100 points of damage.")
	state.HandleLine("[Sun Dec 13 12:01:36 2026] You have slain judicator of Di`Zok!")
	state.HandleLine("[Sun Dec 13 12:13:00 2026] You slash judicator of Di`Zok for 300 points of damage.")

	snap := state.GetSnapshot()
	if len(snap.Targets) != 2 {
		t.Fatalf("Expected two judicator rows, got %d", len(snap.Targets))
	}
	if snap.Targets[0].IsDead || snap.Targets[0].TotalDamage != 300 {
		t.Errorf("Expected the live judicator first with 300 damage, got dead=%v damage=%d", snap.Targets[0].IsDead, snap.Targets[0].TotalDamage)
	}
	if !snap.Targets[1].IsDead || snap.Targets[1].TotalDamage != 100 {
		t.Errorf("Expected the killed judicator second with 100 damage, got dead=%v damage=%d", snap.Targets[1].IsDead, snap.Targets[1].TotalDamage)
	}
}

func TestSelfDamageIgnored(t *testing.T) {
	ec := NewEntityClassifier("Ichur", nil)
	if _, matched := ParseCombatMessage("You hit yourself for 120 points of magic damage by Drain Spirit X.", "Ichur", "", ec); matched {
		t.Errorf("Expected a lifetap hitting yourself to be ignored")
	}
}

func TestResistDirection(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.HandleLine("[Sun Dec 13 20:00:00 2026] You resist a sorcerer of Di`Zok's Greater Fetter!")
	state.HandleLine("[Sun Dec 13 20:00:01 2026] A sarnak janissary resisted your Tashania!")
	state.HandleLine("[Sun Dec 13 20:00:02 2026] A sarnak janissary is immune to your Mesmerization!")
	snap := state.GetSnapshot()
	if snap.ResistedByYou != 1 || snap.Resists != 2 {
		t.Errorf("Expected you resisted 1 and mobs resisted 2, got %d and %d", snap.ResistedByYou, snap.Resists)
	}
}

func TestMarkedEnemyIsATarget(t *testing.T) {
	t.Chdir(t.TempDir()) // SetEnemy saves enemies.json in the working folder
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.SetEnemy("Trakanon", true)
	state.HandleLine("[Sat Dec 12 20:17:00 2026] You slash Trakanon for 200 points of damage.")
	state.HandleLine("[Sat Dec 12 20:17:01 2026] Trakanon bites YOU for 500 points of damage.")

	snap := state.GetSnapshot()
	for _, p := range snap.Players {
		if p.Name == "Trakanon" {
			t.Errorf("Trakanon is marked as an enemy but is in the party")
		}
	}
	if len(snap.Targets) != 1 || snap.Targets[0].Name != "Trakanon" || snap.Targets[0].TotalDamage != 200 {
		t.Errorf("Expected Trakanon as a target with 200 damage, got %+v", snap.Targets)
	}
	if snap.IncomingDmg != 500 {
		t.Errorf("Expected 500 incoming from Trakanon, got %d", snap.IncomingDmg)
	}

	// Remembered by a new session
	again, _ := NewStateManager("", "Ichur", "", 8080, 7)
	if len(again.GetSnapshot().Enemies) != 1 {
		t.Errorf("Expected the enemy list to be loaded from enemies.json")
	}
}

func TestVerbWordMatching(t *testing.T) {
	cases := map[string]bool{
		"You slash a fire beetle for 10 points of damage.":           true,
		"You slashes a fire beetle for 10 points of damage.":         true,
		"You begin casting Allure VII.":                              false,
		"Dizdain frenzies on a fire beetle for 10 points of damage.": true,
	}
	for msg, want := range cases {
		got := isDamageVerb(msg) || hasWordFrom(msg, meleeVerbs)
		if got != want {
			t.Errorf("%q: got %v, want %v", msg, got, want)
		}
	}
}

func TestWeaponProcVsCastSpell(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.HandleLine("[Sun Dec 13 20:00:00 2026] You begin casting Rend IV.")
	state.HandleLine("[Sun Dec 13 20:00:02 2026] You hit a ghoul for 500 points of magic damage by Rend IV.")
	state.HandleLine("[Sun Dec 13 20:00:03 2026] You hit a ghoul for 120 points of magic damage by Reaving Strike.")
	state.HandleLine("[Sun Dec 13 20:00:04 2026] A ghoul resisted your Rend IV!")

	snap := state.GetSnapshot()
	if snap.SpellDamage != 500 {
		t.Errorf("Expected the cast Rend (500) as spell damage, got %d", snap.SpellDamage)
	}
	if snap.MeleeSubTypes["Proc: Reaving Strike"] != 120 || snap.ProcHits["Proc: Reaving Strike"] != 1 {
		t.Errorf("Expected Reaving Strike as a 120-damage proc under melee, got %d (%d hits)", snap.MeleeSubTypes["Proc: Reaving Strike"], snap.ProcHits["Proc: Reaving Strike"])
	}
	if len(snap.Targets) != 1 || snap.Targets[0].Resisted != 1 || snap.Targets[0].SpellHits != 2 {
		t.Errorf("Expected the ghoul to show 1 resisted of 3, got %+v", snap.Targets)
	}
}

func TestSummonedPetIsYours(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.HandleLine("[Sun Dec 13 20:00:00 2026] You begin casting Cavorting Bones.")
	state.HandleLine("[Sun Dec 13 20:00:05 2026] Karer says, 'Following you, Master.'")
	state.HandleLine("[Sun Dec 13 20:00:10 2026] Karer hits a rat for 40 points of damage.")
	// Someone else's pet, long after any cast of yours, stays as it was.
	state.HandleLine("[Sun Dec 13 20:05:00 2026] Xonantik says, 'Following you, Master.'")

	snap := state.GetSnapshot()
	for _, p := range snap.Players {
		if p.Name == "Karer" {
			t.Errorf("Karer is your summoned pet but is listed as a player")
		}
		if p.Name == "Ichur" && p.PetDamage != 40 {
			t.Errorf("Expected Karer's 40 damage as Ichur's pet damage, got %d", p.PetDamage)
		}
	}
	if state.petOwners["Xonantik"] != "" {
		t.Errorf("Xonantik spoke 5 minutes after your cast and shouldn't be counted as your pet")
	}
}

func TestEncountersSplitAfterQuiet(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	lines := []string{
		"[Sun Dec 13 20:00:00 2026] You slash a ghoul for 100 points of damage.",
		"[Sun Dec 13 20:00:02 2026] A ghoul hits YOU for 30 points of damage.",
		"[Sun Dec 13 20:00:03 2026] You slash a rat for 50 points of damage.",
		"[Sun Dec 13 20:00:04 2026] You have slain a ghoul!",
		"[Sun Dec 13 20:00:20 2026] You slash a ghoul for 70 points of damage.", // 16s later: new fight
	}
	for _, l := range lines {
		state.HandleLine(l)
	}
	page := state.Encounters("", 0, 10)
	if page.All != 2 {
		t.Fatalf("Expected 2 encounters, got %d", page.All)
	}
	first := page.Encounters[1] // newest first
	if first.Name != "a ghoul" || first.OtherMobs != 1 || first.Damage != 150 || first.Incoming != 30 || first.Kills != 1 {
		t.Errorf("First fight: got %+v", first)
	}
	if first.Active != 4 {
		t.Errorf("Expected 4 active seconds (20:00:00 to 20:00:03, counted inclusively), got %.0f", first.Active)
	}
	if got := state.Encounters("rat", 0, 10).Total; got != 1 {
		t.Errorf("Searching 'rat' should find 1 encounter, got %d", got)
	}
}

func TestLoadoutTagsEncounters(t *testing.T) {
	t.Chdir(t.TempDir()) // loadouts.json is written in the working folder
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.HandleLine("[Sun Dec 13 20:00:00 2026] You slash a ghoul for 100 points of damage.")
	state.HandleLine("[Sun Dec 13 21:00:00 2026] You slash a rat for 100 points of damage.")

	// Review the first fight and tag that range with a loadout.
	if err := state.SetTimeRange("2026-12-13T20:00", "2026-12-13T20:30", "auto"); err != nil {
		t.Fatal(err)
	}
	sk := state.UseLoadout(Loadout{Classes: [3]string{"SK", "Wiz", "Enc"}, Weapon: "Bloodmoon", Level: 60}, true)
	if sk.Label() != "SK/Wiz/Enc · Bloodmoon · 60" {
		t.Errorf("Unexpected label %q", sk.Label())
	}
	page := state.Encounters("", 0, 10)
	if page.Encounters[1].LoadoutName != sk.Label() || page.Encounters[0].LoadoutID != 0 {
		t.Errorf("Expected only the reviewed fight tagged, got %q and %q", page.Encounters[1].LoadoutName, page.Encounters[0].LoadoutName)
	}
	if got := state.Encounters("wiz", 0, 10).Total; got != 1 {
		t.Errorf("Searching the loadout should find 1 encounter, got %d", got)
	}
	// Using the same setup again doesn't make a duplicate.
	again := state.UseLoadout(Loadout{Classes: [3]string{"sk", "wiz", "enc"}, Weapon: "bloodmoon", Level: 60}, false)
	if again.ID != sk.ID {
		t.Errorf("Expected the existing loadout to be reused")
	}
}

func TestKillsOnlyCountWhenYourSideKills(t *testing.T) {
	t.Chdir(t.TempDir())
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.SetEnemy("Trakanon", true)
	// A froglok fought earlier, then charmed and killed by Trakanon.
	state.HandleLine("[Sat Dec 12 20:08:00 2026] You slash froglok reet knight for 50 points of damage.")
	state.HandleLine("[Sat Dec 12 20:08:30 2026] froglok reet knight has been charmed.")
	state.HandleLine("[Sat Dec 12 20:10:16 2026] You slash Trakanon for 300 points of damage.")
	state.HandleLine("[Sat Dec 12 20:10:21 2026] Froglok reet knight has been slain by Trakanon!")
	state.HandleLine("[Sat Dec 12 20:10:22 2026] You slash Trakanon for 300 points of damage.")
	// Something else dies to Trakanon too: not a kill either.
	state.HandleLine("[Sat Dec 12 20:10:23 2026] Jantik has been slain by Trakanon!")

	page := state.Encounters("trakanon", 0, 10)
	if page.Total != 1 || page.Encounters[0].Kills != 0 || page.Encounters[0].OtherMobs != 0 {
		for _, e := range page.Encounters {
			t.Logf("%s %s +%d kills %d", e.Start, e.Name, e.OtherMobs, e.Kills)
		}
		t.Fatalf("Expected one Trakanon fight with no kills and no other mobs, got %d", page.Total)
	}
	if len(state.charmedMobs) != 0 {
		t.Errorf("The charmed froglok died, so the charm should have ended")
	}
	state.HandleLine("[Sat Dec 12 20:10:24 2026] You have slain Trakanon!")
	if k := state.Encounters("trakanon", 0, 10).Encounters[0].Kills; k != 1 {
		t.Errorf("Expected 1 kill after 'You have slain Trakanon!', got %d", k)
	}
}

func TestDeathRecap(t *testing.T) {
	t.Chdir(t.TempDir())
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.SetEnemy("Trakanon", true)
	for _, l := range []string{
		"[Sat Dec 12 20:17:30 2026] Trakanon pierces YOU for 999 points of damage.", // 19s before: outside the recap
		"[Sat Dec 12 20:17:42 2026] Trakanon pierces YOU for 290 points of damage.",
		"[Sat Dec 12 20:17:47 2026] You healed Ichur for 441 hit points by Life Leech.",
		"[Sat Dec 12 20:17:49 2026] Trakanon hit you for 1200 points of magic damage by Deadly Lifetap.",
		"[Sat Dec 12 20:17:49 2026] You have been knocked unconscious!",
		"[Sat Dec 12 20:17:49 2026] You have been slain by Trakanon!",
	} {
		state.HandleLine(l)
	}
	page := state.Encounters("", 0, 10)
	if len(page.Encounters) != 2 || page.Encounters[0].Deaths != 1 || page.Encounters[0].Killer != "Trakanon" {
		t.Fatalf("Expected the last fight to show one death to Trakanon, got %+v", page.Encounters)
	}
	d := state.DeathsForEncounter(page.Encounters[0].Start)[0]
	if d.Taken != 1490 || d.Healed != 441 || len(d.Lines) != 3 {
		t.Errorf("Expected 1490 taken, 441 healed, 3 lines in the last 15s; got %d, %d, %d", d.Taken, d.Healed, len(d.Lines))
	}
}

func TestSessionExperience(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	for _, l := range []string{
		"[Sun Dec 13 10:00:00 2026] Welcome to EverQuest Legends!",
		"[Sun Dec 13 10:00:05 2026] You have entered Chardok.",
		"[Sun Dec 13 10:10:00 2026] You gain experience! (1.5%)",
		"[Sun Dec 13 10:30:00 2026] You gain experience (with a bonus)! (2.5%)",
		"[Sun Dec 13 10:30:01 2026] You have entered Everfrost Peaks.",
		"[Sun Dec 13 10:45:00 2026] You gain party experience! (1%)",
		"[Sun Dec 13 10:59:00 2026] You have gained a level! Welcome to level 53!",
		"[Sun Dec 13 12:00:00 2026] You gain experience!", // over 30 minutes later: new session
	} {
		state.HandleLine(l)
	}
	ss := state.Sessions()
	if len(ss) != 2 {
		t.Fatalf("Expected 2 sessions, got %d", len(ss))
	}
	first := ss[1]
	if first.XP != 5 || len(first.Segments) != 2 || first.Segments[0].Zone != "Chardok" || first.Segments[1].LevelEnd != 53 {
		t.Errorf("First session: got XP %.1f, segments %+v", first.XP, first.Segments)
	}
	if ss[0].XPUnmeasured != 1 {
		t.Errorf("Expected the gain without a %% counted as unmeasured, got %d", ss[0].XPUnmeasured)
	}
}

func TestPersonalBestsSoloAndGroup(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	for _, l := range []string{
		// Solo fight: 1000 over 2 seconds.
		"[Sun Dec 13 10:00:00 2026] You slash a ghoul for 400 points of damage.",
		"[Sun Dec 13 10:00:01 2026] You slash a ghoul for 600 points of damage. (Critical)",
		// Group fight a minute later: a groupmate joins in, and you hit harder.
		"[Sun Dec 13 10:01:00 2026] You slash a rat for 3000 points of damage.",
		"[Sun Dec 13 10:01:01 2026] Dizdain slashes a rat for 900 points of damage.",
	} {
		state.HandleLine(l)
	}
	rows := state.PersonalBests()
	if len(rows) != 1 {
		t.Fatalf("Expected one loadout row, got %d", len(rows))
	}
	b := rows[0]
	if b.Solo.DPS10 == nil || b.Solo.DPS10.Value != 100 || b.Solo.Hit.Value != 600 || b.Solo.Hit.Hit.Label != "Critical" {
		t.Errorf("Solo bests: got %+v / %+v", b.Solo.DPS10, b.Solo.Hit)
	}
	if b.Group.DPS10 == nil || b.Group.DPS10.Value != 300 || b.Group.Hit.Value != 3000 {
		t.Errorf("Group bests should hold the 3000 hit without touching solo, got %+v", b.Group)
	}
}

func TestCharNameFromAnyPath(t *testing.T) {
	for path, want := range map[string]string{
		"/home/rbroyles/apps/EverQuest Legends/Logs/eqlog_Ichur_neriak.txt": "Ichur",
		`C:\Users\Guildie\EverQuest Legends\Logs\eqlog_Zasarab_neriak.txt`:  "Zasarab",
		"eqlog_Dizdain_neriak.txt": "Dizdain",
		`C:\logs\sample_log.txt`:   "Player",
	} {
		if got := extractCharName(path); got != want {
			t.Errorf("extractCharName(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestSettingsMoveToSettingsFolder(t *testing.T) {
	old := t.TempDir()
	t.Chdir(old)
	os.WriteFile("loadouts.json", []byte(`{"loadouts":[]}`), 0644)
	os.WriteFile("enemies.json", []byte(`["Trakanon"]`), 0644)

	settings := filepath.Join(t.TempDir(), "eql-dps")
	defer func() { dataDir = "" }()
	if err := setUpDataDir(settings); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"loadouts.json", "enemies.json"} {
		if _, err := os.Stat(filepath.Join(settings, f)); err != nil {
			t.Errorf("Expected %s copied into the settings folder", f)
		}
	}
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	if got := state.GetSnapshot().Enemies; len(got) != 1 || got[0] != "Trakanon" {
		t.Errorf("Expected enemies read from the settings folder, got %v", got)
	}
	// A second start doesn't overwrite what's already there.
	os.WriteFile("enemies.json", []byte(`["Someone Else"]`), 0644)
	setUpDataDir(settings)
	if data, _ := os.ReadFile(filepath.Join(settings, "enemies.json")); string(data) != `["Trakanon"]` {
		t.Errorf("Settings already in the folder were overwritten: %s", data)
	}
}

// A monk's fists log as "You hit", like a spell but with no spell named.
func TestPlainHitIsMelee(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "", 8080, 7)
	state.HandleLine("[Fri Jan 01 11:15:41 2027] You hit An Iksar Trustee for 139 points of damage.")
	state.HandleLine("[Fri Jan 01 11:15:42 2027] You hit An Iksar Trustee for 1 point of damage.")
	state.HandleLine("[Fri Jan 01 11:15:45 2027] You hit An Iksar Trustee for 211 points of damage. (Critical)")
	state.HandleLine("[Fri Jan 01 11:15:46 2027] You begin casting Lava Bolt IV.")
	state.HandleLine("[Fri Jan 01 11:15:47 2027] You hit An Iksar Trustee for 500 points of fire damage by Lava Bolt IV.")

	snap := state.GetSnapshot()
	if snap.MeleeDamage != 351 || snap.SpellDamage != 500 {
		t.Errorf("melee %d, spell %d; want 351 and 500", snap.MeleeDamage, snap.SpellDamage)
	}
	if snap.MeleeSubTypes["Critical"] != 211 {
		t.Errorf("melee crits = %d, want 211", snap.MeleeSubTypes["Critical"])
	}
}

func TestDamageShieldOwner(t *testing.T) {
	state, _ := NewStateManager("", "Ichur", "Karn", 8080, 7)
	for _, l := range []string{
		"An Iksar Trustee is burned by Karn's flames for 51 points of non-melee damage.",
		"An Iksar Trustee is pierced by YOUR thorns for 35 points of non-melee damage.",
		"An Iksar Trustee is tormented by YOUR frost for 20 points of non-melee damage.",
		"YOU are burned by a drolvarg's flames for 7 points of non-melee damage!",
		"YOU are pierced by a Di`Zok Underling's thorns for 2 points of non-melee damage!",
		"Karn is burned by a drolvarg's flames for 3 points of non-melee damage.",
	} {
		state.HandleLine("[Fri Jan 01 11:15:41 2027] " + l)
	}

	snap := state.GetSnapshot()
	if got := petDamageOf(snap, "Ichur", "Karn"); got != 51 {
		t.Errorf("Karn's shield damage = %d, want 51", got)
	}
	if snap.SpellDamage != 55 || snap.TotalDamage != 106 {
		t.Errorf("your shields %d, total %d; want 55 and 106", snap.SpellDamage, snap.TotalDamage)
	}
	if got := snap.SpellSubTypes["Damage Shield"]; got != 55 {
		t.Errorf("damage shield under your spells = %d, want 55 (without Karn's)", got)
	}
	if snap.IncomingDmg != 12 {
		t.Errorf("incoming = %d, want 12", snap.IncomingDmg)
	}
}
