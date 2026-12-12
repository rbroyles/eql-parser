package main

import (
	"strconv"
	"strings"
	"time"
)

func ParseLogLine(line string) (time.Time, string, bool) {
	idx := strings.Index(line, "] ")
	if idx == -1 {
		return time.Time{}, "", false
	}
	timestampStr := strings.TrimPrefix(line[:idx], "[")
	msg := strings.TrimSpace(line[idx+2:])

	timestamp, err := time.Parse("Mon Jan 02 15:04:05 2006", timestampStr)
	if err != nil {
		if len(timestampStr) >= 19 {
			timestamp, _ = time.Parse("Mon Jan 02 15:04:05 2006", timestampStr[:19]+" 2026")
		}
	}
	return timestamp, msg, true
}

type CombatEvent struct {
	Source     string
	Target     string
	Amount     int64
	DamageType string // Melee, Spell, DoT, Pet, Healing, Incoming, Resist, Proc, Critical
	SubType    string // crit, resist, proc, incoming, etc.
	PetName    string
}

func ParseCombatMessage(msg string, charName, petName string, ecOpt ...*EntityClassifier) (CombatEvent, bool) {
	var ec *EntityClassifier
	if len(ecOpt) > 0 && ecOpt[0] != nil {
		ec = ecOpt[0]
	} else {
		ec = NewEntityClassifier(charName, nil)
	}
	ec.ObserveLine(msg)

	isCrit := strings.Contains(msg, "(Critical)")

	// 1. Charmed pet detection: "<PetName> has been charmed."
	if strings.HasSuffix(msg, " has been charmed.") {
		name := strings.TrimSuffix(msg, " has been charmed.")
		return CombatEvent{
			Source:     "System",
			Target:     name,
			DamageType: "Charm",
			SubType:    "charm",
		}, true
	}

	// 2. Resists & Immunities: "A fire giant warrior resisted your..." or "Your target is immune..."
	if strings.Contains(msg, " resisted your ") || strings.Contains(msg, " is immune to ") || strings.Contains(msg, "You resist a ") {
		return CombatEvent{
			Source:     charName,
			DamageType: "Resist",
			SubType:    "resist",
		}, true
	}

	// 3. Procs / Weapon triggers: "Your <Item> shimmers briefly." or "flickers with a pale light."
	if strings.HasPrefix(msg, "Your ") && (strings.Contains(msg, " shimmers ") || strings.Contains(msg, " flickers ") || strings.Contains(msg, " feels alive ")) {
		return CombatEvent{
			Source:     charName,
			DamageType: "Proc",
			SubType:    "proc",
		}, true
	}

	// 4. Healing: "You healed..." or "<Target> healed..."
	if strings.Contains(msg, " healed ") {
		amount := extractHealAmount(msg)
		if amount > 0 {
			healer := "Self"
			if strings.HasPrefix(msg, "You healed ") {
				healer = charName
			} else if idx := strings.Index(msg, " healed "); idx > 0 {
				healer = cleanEntityName(msg[:idx])
			}
			// Ignore NPC/mob heals so they don't count as player healing
			if !ec.IsPlayer(healer) {
				return CombatEvent{}, false
			}
			target := extractHealTarget(msg)
			return CombatEvent{
				Source:     healer,
				Target:     target,
				Amount:     amount,
				DamageType: "Healing",
				SubType:    "heal",
			}, true
		}
	}

		// All combat verbs for unified handling
	var allCombatVerbs = []string{
		" hits ", " cleaves ", " bashes ", " kicks ", " frenzies on ",
		" slashes ", " pierces ", " crushes ", " claws ", " bites ",
		" stings ", " punches ", " slices ", " mauls ", " gores ",
		" backstabs ", " strikes ", " shoots ", " reaves ",
	}

	// Unified Melee / Physical Combat Handler (incoming vs outgoing based on target)
	for _, verb := range allCombatVerbs {
		if strings.Contains(msg, verb) && strings.Contains(msg, " for ") {
			attacker := cleanEntityName(extractAttackerForMessage(msg))
			target := cleanEntityName(extractTargetAfterVerb(msg))
			amount := extractDamageAmount(msg)

			if amount > 0 && target != "" {
				// If the TARGET is a player (YOU, Ichur, Jdawg, Empty, etc.) or a pet, it is INCOMING damage.
				_, targetIsPet := extractPetOwner(target)
				if strings.EqualFold(target, "you") || ec.IsPlayer(target) || targetIsPet {
					return CombatEvent{
						Source:     attacker,
						Target:     target,
						Amount:     amount,
						DamageType: "Incoming",
						SubType:    "incoming",
					}, true
				}

				// Otherwise, a player or pet is damaging an enemy target.
				if attacker != "YOU" && attacker != "You" {
					source := attacker
					var petNameVal string
					if owner, isOwnedPet := extractPetOwner(attacker); isOwnedPet {
						source = owner
						petNameVal = attacker
					} else if isPetSource(attacker, petName, nil) {
						petNameVal = attacker
					}
					subType := "melee"
					if subTag := extractCombatSubType(msg, false); subTag != "" {
						subType = subTag
					} else if isCrit {
						subType = "Critical"
					}
					return CombatEvent{
						Source:     source,
						Target:     target,
						Amount:     amount,
						DamageType: "Melee",
						SubType:    subType,
						PetName:    petNameVal,
					}, true
				}
			}
		}
	}

	// 5. Spell / DD: "<Source> hit <Target> for <N> points of ... by <Spell>."
	if strings.HasPrefix(msg, "You hit ") || (strings.Contains(msg, " hit ") && strings.Contains(msg, " by ") && !strings.Contains(msg, " tries to ")) {
		var source, target string
		if strings.HasPrefix(msg, "You hit ") {
			source = charName
			target = cleanEntityName(extractTargetBetween(msg, "You hit ", " for "))
		} else {
			hitIdx := strings.Index(msg, " hit ")
			source = cleanEntityName(msg[:hitIdx])
			target = cleanEntityName(extractTargetBetween(msg, " hit ", " for "))
		}
		amount := extractDamageAmount(msg)
		if amount > 0 && target != "" {
			// Check if a mob cast a spell on YOU ("you") or a groupmate/pet
			_, targetIsPet := extractPetOwner(target)
			if strings.EqualFold(target, "you") || ec.IsPlayer(target) || targetIsPet {
				return CombatEvent{
					Source:     source,
					Target:     target,
					Amount:     amount,
					DamageType: "Incoming",
					SubType:    "incoming",
				}, true
			}

			subType := "spell"
			if subTag := extractCombatSubType(msg, true); subTag != "" {
				subType = subTag
			} else if isCrit {
				subType = "Critical"
			}
			var petNameVal string
			src := source
			if owner, isOwnedPet := extractPetOwner(source); isOwnedPet {
				src = owner
				petNameVal = source
			} else if isPetSource(source, petName, nil) {
				petNameVal = source
			}
			return CombatEvent{
				Source:     src,
				Target:     target,
				Amount:     amount,
				DamageType: "Spell",
				SubType:    subType,
				PetName:    petNameVal,
			}, true
		}
	}

	// 6. Player Melee Outgoing: "You <verb> <Target> for <N> points of damage."
	if strings.HasPrefix(msg, "You ") && isDamageVerb(msg) {
		target := extractTargetAfterVerb(msg)
		amount := extractDamageAmount(msg)
		if amount > 0 && target != "" {
			subType := "melee"
			if subTag := extractCombatSubType(msg, false); subTag != "" {
				subType = subTag
			} else if isCrit {
				subType = "Critical"
			}
			return CombatEvent{
				Source:     charName,
				Target:     target,
				Amount:     amount,
				DamageType: "Melee",
				SubType:    subType,
			}, true
		}
	}

	// 7. DoT Outgoing: "<Target> has taken <N> [points of] damage from <Spell> [by <Source>]."
	if strings.Contains(msg, " has taken ") && (strings.Contains(msg, "points of damage from") || strings.Contains(msg, "damage from")) {
		parts := strings.Split(msg, " has taken ")
		if len(parts) == 2 {
			target := cleanEntityName(parts[0])
			amount := extractDamageAmount(msg)
			source := charName
			if strings.Contains(msg, " by ") {
				byParts := strings.Split(msg, " by ")
				if len(byParts) > 1 {
					possibleSource := strings.TrimSuffix(byParts[len(byParts)-1], ".")
					if possibleSource != "" {
						source = cleanEntityName(possibleSource)
					}
				}
			}
			if strings.Contains(msg, " from your ") {
				source = charName
			}
			if amount > 0 {
				subType := "dot"
				if subTag := extractCombatSubType(msg, true); subTag != "" {
					subType = subTag
				} else if isCrit {
					subType = "Critical"
				}
				var petNameVal string
				src := source
				if owner, isOwnedPet := extractPetOwner(source); isOwnedPet {
					src = owner
					petNameVal = source
				} else if isPetSource(source, petName, nil) {
					petNameVal = source
				}
				return CombatEvent{
					Source:     src,
					Target:     target,
					Amount:     amount,
					DamageType: "DoT",
					SubType:    subType,
					PetName:    petNameVal,
				}, true
			}
		}
	}

	// 9. Damage Shield / Non-Melee Burn
	if strings.Contains(msg, "is burned by") || strings.Contains(msg, "are burned by") || strings.Contains(msg, "is pierced by YOUR thorns") {
		amount := extractDamageAmount(msg)
		target := extractTargetBefore(msg, " is burned by")
		if target == "" {
			target = extractTargetBefore(msg, " are burned by")
		}
		if target == "" && strings.Contains(msg, "is pierced by YOUR thorns") {
			target = extractTargetBefore(msg, " is pierced by")
		}
		if amount > 0 {
			return CombatEvent{
				Source:     charName,
				Target:     target,
				Amount:     amount,
				DamageType: "Spell",
				SubType:    "Damage Shield",
			}, true
		}
	}

	return CombatEvent{}, false
}

func isDamageVerb(msg string) bool {
	verbs := []string{"hit", "slash", "pierce", "crush", "claw", "bite", "sting", "maul", "gore", "punch", "kick", "bash", "backstab", "strike", "frenzy", "shoot", "reave"}
	for _, v := range verbs {
		if strings.Contains(msg, " "+v+" ") || strings.Contains(msg, " "+v+"es ") {
			return true
		}
	}
	return false
}

func cleanEntityName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimSuffix(name, "(Critical)")
	name = strings.TrimSpace(name)
	name = strings.TrimRight(name, ".,!?:;")
	name = strings.TrimSpace(name)

	if strings.HasPrefix(name, "A ") {
		name = "a " + name[2:]
	} else if strings.HasPrefix(name, "An ") {
		name = "an " + name[3:]
	}
	return name
}

func extractTargetAfterVerb(msg string) string {
	forIdx := strings.LastIndex(msg, " for ")
	if forIdx == -1 {
		return ""
	}
	prefix := msg[:forIdx]
	verbs := []string{" hits ", " hit ", " slashes ", " slash ", " pierces ", " pierce ", " crushes ", " crush ", " claws ", " claw ", " bites ", " bite ", " stings ", " sting ", " mauls ", " maul ", " gores ", " gore ", " punches ", " punch ", " kicks ", " kick ", " bashes ", " bash ", " backstabs ", " backstab ", " strikes ", " strike ", " frenzies on ", " frenzy on ", " shoots ", " shoot ", " reaves ", " reave ", " cleaves ", " cleave ", " slices ", " slice "}
	for _, v := range verbs {
		if idx := strings.Index(prefix, v); idx != -1 {
			target := prefix[idx+len(v):]
			return cleanEntityName(target)
		}
	}
	return ""
}

func extractAttackerBefore(msg string) string {
	return extractAttackerForMessage(msg)
}

func extractAttackerForMessage(msg string) string {
	verbs := []string{" hits ", " slashes ", " pierces ", " crushes ", " claws ", " bites ", " stings ", " mauls ", " gores ", " punches ", " kicks ", " bashes ", " backstabs ", " strikes ", " frenzies on ", " shoots ", " reaves ", " cleaves ", " slices "}
	earliestIdx := len(msg)
	foundAttacker := "Enemy"

	for _, v := range verbs {
		if idx := strings.Index(msg, v); idx != -1 && idx < earliestIdx {
			earliestIdx = idx
			raw := strings.TrimSpace(msg[:idx])
			raw = strings.TrimSuffix(raw, "(Critical)")
			foundAttacker = strings.TrimSpace(raw)
		}
	}
	return foundAttacker
}

func extractTargetBefore(msg, substr string) string {
	idx := strings.Index(msg, substr)
	if idx == -1 {
		return ""
	}
	return strings.TrimSpace(msg[:idx])
}

func extractTargetBetween(msg, start, end string) string {
	startIdx := strings.Index(msg, start)
	if startIdx == -1 {
		return ""
	}
	startIdx += len(start)
	endIdx := strings.Index(msg[startIdx:], end)
	if endIdx == -1 {
		return ""
	}
	return msg[startIdx : startIdx+endIdx]
}

func extractDamageAmount(msg string) int64 {
	forIdx := strings.Index(msg, "for ")
	if forIdx == -1 {
		if takenIdx := strings.Index(msg, "has taken "); takenIdx != -1 {
			sub := msg[takenIdx+10:]
			fields := strings.Fields(sub)
			if len(fields) > 0 {
				cleanField := fields[0]
				if idx := strings.Index(cleanField, "("); idx != -1 {
					cleanField = cleanField[:idx]
				}
				val, err := strconv.ParseInt(cleanField, 10, 64)
				if err == nil {
					return val
				}
			}
		}
		return 0
	}
	sub := msg[forIdx+4:]
	fields := strings.Fields(sub)
	if len(fields) > 0 {
		cleanField := fields[0]
		if idx := strings.Index(cleanField, "("); idx != -1 {
			cleanField = cleanField[:idx]
		}
		val, err := strconv.ParseInt(cleanField, 10, 64)
		if err == nil {
			if val == 0 && len(fields) > 1 {
				nextField := fields[1]
				if strings.HasPrefix(nextField, "(") && strings.HasSuffix(nextField, ")") {
					inner := strings.Trim(nextField, "()")
					if altVal, err := strconv.ParseInt(inner, 10, 64); err == nil {
						return altVal
					}
				}
			}
			return val
		}
	}
	return 0
}

func extractHealAmount(msg string) int64 {
	return extractDamageAmount(msg)
}

type EntityRole int

const (
	RoleUnknown EntityRole = iota
	RolePlayer
	RolePet
	RoleNPC
)

type EntityClassifier struct {
	roles map[string]EntityRole
}

func NewEntityClassifier(charName string, manualPlayers []string) *EntityClassifier {
	ec := &EntityClassifier{
		roles: make(map[string]EntityRole),
	}
	if charName != "" {
		ec.roles[strings.ToLower(charName)] = RolePlayer
	}
	ec.roles["you"] = RolePlayer
	for _, p := range manualPlayers {
		if p = strings.TrimSpace(p); p != "" {
			ec.roles[strings.ToLower(p)] = RolePlayer
		}
	}
	return ec
}

// isValidPlayerName checks EQ naming rules: single word, letters only, starts with uppercase.
func isValidPlayerName(name string) bool {
	if len(name) < 3 || len(name) > 15 {
		return false
	}
	for i, r := range name {
		if i == 0 && (r < 'A' || r > 'Z') {
			return false
		}
		if i > 0 && (r < 'a' || r > 'z') {
			return false
		}
	}
	return true
}

// ObserveLine passively learns who is a player, pet, or NPC from context clues.
func (ec *EntityClassifier) ObserveLine(msg string) {
	// 1. Group / Raid / OOC chat -> guaranteed player
	for _, marker := range []string{" tells the group,", " tells the raid,", " has joined the group.", " has joined the raid."} {
		if idx := strings.Index(msg, marker); idx > 0 {
			name := strings.TrimSpace(msg[:idx])
			if isValidPlayerName(name) {
				ec.roles[strings.ToLower(name)] = RolePlayer
			}
		}
	}

	// 2. Spell fizzles -> guaranteed player
	if strings.HasSuffix(msg, " spell fizzles!") {
		if idx := strings.Index(msg, "'s "); idx > 0 {
			name := strings.TrimSpace(msg[:idx])
			if isValidPlayerName(name) {
				ec.roles[strings.ToLower(name)] = RolePlayer
			}
		}
	}

	// 3. DoT "by <Source>" attribution -> guaranteed player
	if strings.Contains(msg, " has taken ") && strings.Contains(msg, " by ") {
		parts := strings.Split(msg, " by ")
		source := cleanEntityName(parts[len(parts)-1])
		if isValidPlayerName(source) {
			ec.roles[strings.ToLower(source)] = RolePlayer
		}
	}

	// 4. Multi-word or lowercase-leading names are NPCs or Pets
	// e.g., "a loathling lich", "High Priest M`kari", "Cleric of Innoruuk"
	for _, verb := range []string{" hits ", " hit ", " slashes ", " pierces ", " cleaves ", " bashes ", " kicks ", " punches ", " slices ", " begins casting "} {
		if idx := strings.Index(msg, verb); idx > 0 {
			actor := cleanEntityName(msg[:idx])
			if owner, ok := extractPetOwner(actor); ok {
				if isValidPlayerName(owner) {
					ec.roles[strings.ToLower(owner)] = RolePlayer
				}
			}
			lower := strings.ToLower(actor)
			if _, exists := ec.roles[lower]; !exists && actor != "You" && actor != "YOU" {
				if strings.HasPrefix(lower, "a ") || strings.HasPrefix(lower, "an ") {
					// Could be pet or mob; check if it's fighting alongside players
					ec.roles[lower] = RolePet
				} else if !isValidPlayerName(actor) {
					ec.roles[lower] = RoleNPC
				}
			}
		}
	}
}

func (ec *EntityClassifier) IsPlayer(name string) bool {
	clean := cleanEntityName(name)
	lower := strings.ToLower(clean)
	if role, ok := ec.roles[lower]; ok {
		return role == RolePlayer
	}
	// Fallback: single capitalized word not seen as an NPC
	return isValidPlayerName(clean)
}

func isPetSource(attacker string, petName string, petOwners map[string]string) bool {
	if petName != "" && attacker == petName {
		return true
	}
	if petOwners != nil {
		if _, ok := petOwners[attacker]; ok {
			return true
		}
	}
	if _, ok := extractPetOwner(attacker); ok {
		return true
	}
	lower := strings.ToLower(attacker)
	if strings.HasPrefix(lower, "a ") || strings.HasPrefix(lower, "an ") {
		petKeywords := []string{"lich", "warder", "pet", "elemental", "wolf", "skeleton", "familiar", "golem", "drake", "undead", "phantom", "animated", "servant", "guardian", "meteor", "cloud"}
		for _, kw := range petKeywords {
			if strings.Contains(lower, kw) {
				return true
			}
		}
	}
	return false
}

// extractPetOwner returns (ownerName, true) if name matches "<Player>'s <pet>" or "<Player>`s <pet>".
func extractPetOwner(name string) (string, bool) {
	clean := cleanEntityName(name)
	for _, sep := range []string{"`s ", "'s "} {
		if idx := strings.Index(clean, sep); idx > 0 {
			owner := clean[:idx]
			petSuffix := strings.ToLower(clean[idx+len(sep):])
			for _, kw := range []string{"warder", "pet", "elemental", "wolf", "skeleton", "familiar", "golem", "drake", "lich", "phantom", "servant", "guardian", "spirit", "minion"} {
				if strings.Contains(petSuffix, kw) {
					return owner, true
				}
			}
		}
	}
	return "", false
}

func extractCombatSubType(msg string, isSpellOrDot bool) string {
	trimmed := strings.TrimSpace(msg)
	if !strings.HasSuffix(trimmed, ")") {
		return ""
	}
	idx := strings.LastIndex(trimmed, "(")
	if idx == -1 {
		return ""
	}

	tag := strings.TrimSpace(trimmed[idx+1 : len(trimmed)-1])
	if tag == "" {
		return ""
	}

	// Ignore numeric parentheticals (e.g., absorbed/overheal numbers)
	isNumeric := true
	for _, r := range tag {
		if r < '0' || r > '9' {
			isNumeric = false
			break
		}
	}
	if isNumeric {
		return ""
	}

	lower := strings.ToLower(tag)
	if lower == "crit" || lower == "critical" {
		return "Critical"
	}

	// For spells/DoTs, keep any critical/twincast modifier tag
	if isSpellOrDot {
		if strings.Contains(lower, "crit") || strings.Contains(lower, "twincast") {
			return tag
		}
		return ""
	}

	// For melee/ranged, return any trailing EQ combat modifier tag automatically
	// (Crippling Blow, Triple Bow Shot, Headshot, Deadly Strike, Slay Undead, Flurry, Riposte, Strikethrough, etc.)
	return tag
}
func extractHealTarget(msg string) string {
	if strings.HasPrefix(msg, "You healed ") {
		parts := strings.Split(msg, "You healed ")
		if len(parts) > 1 {
			sub := strings.Split(parts[1], " for ")
			return cleanEntityName(sub[0])
		}
	}
	parts := strings.Split(msg, " healed ")
	if len(parts) > 0 {
		return cleanEntityName(parts[0])
	}
	return cleanEntityName("Self")
}
