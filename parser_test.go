package main

import (
	"bufio"
	"fmt"
	"os"
	"testing"
)

func TestParserWithMultiplayerLog(t *testing.T) {
	file, err := os.Open("multiplayerParse.txt")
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
	if len(snap.Targets) > 20 {
		t.Errorf("Expected max 20 targets, got %d", len(snap.Targets))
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
