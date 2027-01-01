package main

import (
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// lastTimestamp remembers the most recent timestamp parsed. Log lines come
// many to a second, so most lines reuse it instead of parsing the date again.
type parsedTimestamp struct {
	text string
	at   time.Time
}

var lastTimestamp atomic.Pointer[parsedTimestamp]

func ParseLogLine(line string) (time.Time, string, bool) {
	idx := strings.Index(line, "] ")
	if idx == -1 {
		return time.Time{}, "", false
	}
	timestampStr := strings.TrimPrefix(line[:idx], "[")
	msg := strings.TrimSpace(line[idx+2:])

	if cached := lastTimestamp.Load(); cached != nil && cached.text == timestampStr {
		return cached.at, msg, true
	}

	// EverQuest writes timestamps in the computer's local time.
	timestamp, err := time.ParseInLocation("Mon Jan 02 15:04:05 2006", timestampStr, time.Local)
	if err != nil {
		if len(timestampStr) >= 19 {
			timestamp, _ = time.ParseInLocation("Mon Jan 02 15:04:05 2006", timestampStr[:19]+" 2026", time.Local)
		}
	}
	lastTimestamp.Store(&parsedTimestamp{text: strings.Clone(timestampStr), at: timestamp})
	return timestamp, msg, true
}

type CombatEvent struct {
	Source     string
	Target     string
	Amount     int64
	DamageType string // Melee, Spell, DoT, Pet, Healing, Incoming, Resist, Charm
	SubType    string // crit, resist, incoming, etc.
	PetName    string
	Spell      string // for "... by <Spell>." hits: the spell name without its rank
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
	// "You resist a ..." is you shrugging off a mob's spell; the others are a
	// mob resisting (or immune to) yours. They're counted separately.
	if strings.HasPrefix(msg, "You resist a ") {
		return CombatEvent{
			Source:     charName,
			DamageType: "Resist",
			SubType:    "you_resisted",
		}, true
	}
	// "Heart harpie resisted your Ice Comet VI!" / "<mob> is immune to <spell>."
	// ("Your target is immune to the stun portion..." names no mob and is
	// only part of a spell, so it isn't counted.)
	for _, marker := range []string{" resisted your ", " is immune to "} {
		if idx := strings.Index(msg, marker); idx > 0 && !strings.HasPrefix(msg, "Your target ") {
			return CombatEvent{
				Source:     charName,
				Target:     cleanEntityName(msg[:idx]),
				DamageType: "Resist",
				SubType:    "resist",
				Spell:      spellBaseName(strings.TrimRight(msg[idx+len(marker):], ".!")),
			}, true
		}
	}

	// Item effects ("Your <item> shimmers briefly.") aren't tracked: worn
	// focus effects fire on nearly every cast. Weapon procs that do damage
	// are picked out from spell hits in the state instead.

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

	// Unified Melee / Physical Combat Handler (incoming vs outgoing based on target)
	// Every melee damage line has " for N points"; skip the verb check on
	// the many lines that don't. Which verb matched doesn't matter below.
	if strings.Contains(msg, " for ") && hasWordFrom(msg, meleeVerbs) {
		{
			attacker := cleanEntityName(extractAttackerForMessage(msg))
			target := cleanEntityName(extractTargetAfterVerb(msg))
			amount := extractDamageAmount(msg)

			if isSelfTarget(target) {
				return CombatEvent{}, false
			}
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
	// A plain "You hit <Target> for <N> points of damage." is a melee swing
	// (a monk's fists, for one) and is left for step 6.
	if (strings.HasPrefix(msg, "You hit ") && !isPlainDamage(msg)) || (strings.Contains(msg, " hit ") && strings.Contains(msg, " by ") && !strings.Contains(msg, " tries to ")) {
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
		// Lifetaps and Mana Conversion log as "You hit yourself for N ...".
		if isSelfTarget(target) {
			return CombatEvent{}, false
		}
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
				Spell:      spellFromHit(msg),
			}, true
		}
	}

	// 6. Player Melee Outgoing: "You <verb> <Target> for <N> points of damage."
	if strings.HasPrefix(msg, "You ") && isDamageVerb(msg) {
		target := extractTargetAfterVerb(msg)
		amount := extractDamageAmount(msg)
		if isSelfTarget(target) {
			return CombatEvent{}, false
		}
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
			// A DoT ticking on YOU, a groupmate, or a pet is incoming damage.
			_, targetIsPet := extractPetOwner(target)
			if amount > 0 && (strings.EqualFold(target, "you") || ec.IsPlayer(target) || targetIsPet) && !strings.EqualFold(source, charName) {
				return CombatEvent{
					Source:     source,
					Target:     target,
					Amount:     amount,
					DamageType: "Incoming",
					SubType:    "incoming",
				}, true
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

	// 9. Damage Shield: "<Target> is burned by <Owner>'s flames for <N> points of non-melee damage."
	if target, owner, ok := parseDamageShield(msg); ok {
		if amount := extractDamageAmount(msg); amount > 0 {
			if strings.EqualFold(owner, "your") {
				return CombatEvent{
					Source:     charName,
					Target:     target,
					Amount:     amount,
					DamageType: "Spell",
					SubType:    "Damage Shield",
				}, true
			}
			// A mob's shield hurting you, a groupmate, or a pet is incoming.
			_, targetIsPet := extractPetOwner(target)
			if strings.EqualFold(target, "you") || ec.IsPlayer(target) || targetIsPet {
				return CombatEvent{
					Source:     owner,
					Target:     target,
					Amount:     amount,
					DamageType: "Incoming",
					SubType:    "incoming",
				}, true
			}
			source := owner
			var petNameVal string
			if petOwner, isOwnedPet := extractPetOwner(owner); isOwnedPet {
				source = petOwner
				petNameVal = owner
			} else if isPetSource(owner, petName, nil) {
				petNameVal = owner
			}
			return CombatEvent{
				Source:     source,
				Target:     target,
				Amount:     amount,
				DamageType: "Spell",
				SubType:    "Damage Shield",
				PetName:    petNameVal,
			}, true
		}
	}

	return CombatEvent{}, false
}

// isPlainDamage is true for "... for N points of damage", with no damage type
// (magic, fire, ...) named: a weapon or fist hit rather than a spell.
func isPlainDamage(msg string) bool {
	return strings.Contains(msg, " points of damage") || strings.Contains(msg, " point of damage")
}

// parseDamageShield splits "<Target> is burned by <Owner>'s flames for N points
// of non-melee damage." into its target and the shield's owner ("YOUR" for
// your own shield).
func parseDamageShield(msg string) (target, owner string, ok bool) {
	if !strings.Contains(msg, " of non-melee damage") {
		return "", "", false
	}
	for _, verb := range []string{" burned by ", " pierced by ", " tormented by "} {
		idx := strings.Index(msg, verb)
		if idx < 0 {
			continue
		}
		target = strings.TrimSuffix(strings.TrimSuffix(msg[:idx], " is"), " are")
		rest := msg[idx+len(verb):]
		if strings.HasPrefix(strings.ToLower(rest), "your ") {
			return cleanEntityName(target), "YOUR", true
		}
		forIdx := strings.LastIndex(rest, " for ")
		if forIdx < 0 {
			return "", "", false
		}
		// Last "'s": the owner can be a pet, as in "Bob's warder's thorns".
		end := strings.LastIndex(rest[:forIdx], "'s ")
		if end <= 0 {
			return "", "", false
		}
		return cleanEntityName(target), cleanEntityName(rest[:end]), true
	}
	return "", "", false
}

// spellFromHit pulls "Reaving Strike" out of
// "You hit a ghoul for 120 points of magic damage by Reaving Strike V. (Critical)".
func spellFromHit(msg string) string {
	idx := strings.LastIndex(msg, " by ")
	if idx < 0 {
		return ""
	}
	name := msg[idx+len(" by "):]
	if end := strings.Index(name, ". "); end >= 0 {
		name = name[:end]
	}
	return spellBaseName(strings.TrimRight(name, ". "))
}

// isSelfTarget is true for "yourself", "himself" and the like: someone
// damaging themselves isn't damage dealt to an enemy.
func isSelfTarget(target string) bool {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "yourself", "himself", "herself", "itself", "themselves":
		return true
	}
	return false
}

// Word sets for matching verbs in one pass over a line instead of searching
// the whole line once per verb. A word matches when it sits between two
// spaces, the same as searching for " word ".
var (
	// Melee lines: "<attacker> <verb> <target> for N points of damage."
	meleeVerbs = wordSet("hits", "cleaves", "bashes", "kicks", "slashes", "pierces", "crushes",
		"claws", "bites", "stings", "punches", "slices", "mauls", "gores", "backstabs",
		"strikes", "shoots", "reaves")

	// "You <verb> <target> for N ...": each verb and its "-es" form.
	youDamageVerbs = func() map[string]bool {
		set := map[string]bool{}
		for _, v := range []string{"hit", "slash", "pierce", "crush", "claw", "bite", "sting", "maul", "gore", "punch", "kick", "bash", "backstab", "strike", "frenzy", "shoot", "reave"} {
			set[v] = true
			set[v+"es"] = true
		}
		return set
	}()
)

func wordSet(words ...string) map[string]bool {
	set := make(map[string]bool, len(words))
	for _, w := range words {
		set[w] = true
	}
	return set
}

// eachWord calls fn with the position of the space before each word that is
// followed by another space, and that word. fn returns false to stop.
func eachWord(msg string, fn func(spaceAt int, word string) bool) {
	i := strings.IndexByte(msg, ' ')
	for i >= 0 {
		j := strings.IndexByte(msg[i+1:], ' ')
		if j < 0 {
			return
		}
		if !fn(i, msg[i+1:i+1+j]) {
			return
		}
		i = i + 1 + j
	}
}

// hasWordFrom reports whether msg contains " w " for some w in set, or the
// "frenzies on " melee form.
func hasWordFrom(msg string, set map[string]bool) bool {
	found := false
	eachWord(msg, func(at int, w string) bool {
		if set[w] || (w == "frenzies" && strings.HasPrefix(msg[at+1+len(w):], " on ")) {
			found = true
			return false
		}
		return true
	})
	return found
}

func isDamageVerb(msg string) bool {
	found := false
	eachWord(msg, func(_ int, w string) bool {
		if youDamageVerbs[w] {
			found = true
			return false
		}
		return true
	})
	return found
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
	// enemies are names you've marked as enemies in the dashboard. They're
	// never treated as players, whatever the log suggests.
	enemies map[string]bool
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
	// All four markers contain " the "; most lines don't, so check that first.
	hasThe := strings.Contains(msg, " the ")
	for _, marker := range []string{" tells the group,", " tells the raid,", " has joined the group.", " has joined the raid."} {
		if !hasThe {
			break
		}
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
	// Only damage lines (" for ") and casting lines can name an actor below.
	if !strings.Contains(msg, " for ") && !strings.Contains(msg, " begins casting ") {
		return
	}
	// First position of each actor verb, found in one pass, then handled in
	// this order (same as searching for each " verb " in turn).
	var firstAt [len(actorVerbs)]int
	for i := range firstAt {
		firstAt[i] = -1
	}
	eachWord(msg, func(at int, w string) bool {
		if w == "begins" {
			if strings.HasPrefix(msg[at+len(" begins"):], " casting ") {
				w = "begins casting"
			} else {
				return true
			}
		}
		if k, ok := actorVerbIndex[w]; ok && firstAt[k] < 0 {
			firstAt[k] = at
		}
		return true
	})
	for _, idx := range firstAt {
		if idx > 0 {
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

// Verbs that name the actor before them, in the order they're handled.
var actorVerbs = [...]string{"hits", "hit", "slashes", "pierces", "cleaves", "bashes", "kicks", "punches", "slices", "begins casting"}

var actorVerbIndex = func() map[string]int {
	m := make(map[string]int, len(actorVerbs))
	for i, v := range actorVerbs {
		m[v] = i
	}
	return m
}()

func (ec *EntityClassifier) IsPlayer(name string) bool {
	clean := cleanEntityName(name)
	lower := strings.ToLower(clean)
	if ec.enemies[lower] {
		return false
	}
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
