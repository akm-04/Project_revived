package replayschema

import (
	"strconv"
)

func checkSemantics(root *value) *Error {
	fighters, present := root.field("fighter")
	if !present || fighters.kind != kindObjectValue {
		return newError(RuleSemantic, "$", "fighter map is missing")
	}
	attributes, present := root.field("hero_collect_attr")
	if !present || attributes.kind != kindObjectValue {
		return newError(RuleSemantic, "$", "hero_collect_attr map is missing")
	}
	bookCounts, present := root.field("zhuge_book_skill_num")
	if !present || bookCounts.kind != kindObjectValue {
		return newError(RuleSemantic, "$", "zhuge_book_skill_num map is missing")
	}

	fighterKeys := make(map[string]struct{}, len(fighters.members))
	for _, fighterMember := range fighters.members {
		fighterKeys[fighterMember.name] = struct{}{}
	}
	path := &pathBuffer{}
	for _, fighterMember := range fighters.members {
		path.pushField("fighter")
		path.pushField(fighterMember.name)
		failure := checkFighterSemantics(fighterMember.name, fighterMember.value, path, fighterKeys, attributes, bookCounts)
		path.pop()
		path.pop()
		if failure != nil {
			return failure
		}
	}
	return nil
}

func checkFighterSemantics(fighterKey string, fighter *value, path *pathBuffer, fighterKeys map[string]struct{}, attributes *value, bookCounts *value) *Error {
	if failure := checkPlayerContext(fighter, path, attributes, bookCounts); failure != nil {
		return failure
	}
	if summoner, present := fighter.field("summoner_fighter_index"); present {
		path.pushField("summoner_fighter_index")
		_, known := fighterKeys[summoner.stringValue()]
		if !known {
			return newError(RuleSemantic, path.String(), "%q is not a fighter key", summoner.stringValue())
		}
		path.pop()
	}
	if specialUnits, present := fighter.field("special_units"); present && specialUnits.kind == kindArrayValue {
		path.pushField("special_units")
		for position, unit := range specialUnits.elements {
			path.pushIndex(position)
			if failure := checkUnitSemantics(unit, fighterKey, path, fighterKeys); failure != nil {
				return failure
			}
			path.pop()
		}
		path.pop()
	}
	for _, skillField := range []string{"skills", "special_skills"} {
		skills, present := fighter.field(skillField)
		if !present || skills.kind != kindArrayValue {
			continue
		}
		path.pushField(skillField)
		for skillPosition, skill := range skills.elements {
			path.pushIndex(skillPosition)
			queue, present := skill.field("queue")
			if !present || queue.kind != kindArrayValue {
				path.pop()
				continue
			}
			path.pushField("queue")
			for entryPosition, entry := range queue.elements {
				path.pushIndex(entryPosition)
				failure := checkQueueTargets(entry, path, fighterKeys)
				if failure == nil {
					failure = checkQueueUnits(entry, fighterKey, path, fighterKeys)
				}
				path.pop()
				if failure != nil {
					return failure
				}
			}
			path.pop()
			path.pop()
		}
		path.pop()
	}
	return nil
}

func checkPlayerContext(fighter *value, path *pathBuffer, attributes *value, bookCounts *value) *Error {
	hero, present := fighter.field("hero")
	if !present {
		return newError(RuleSemantic, path.String(), "hero is missing")
	}
	player, present := hero.field("player_id")
	if !present {
		return nil
	}
	playerID, isInteger := player.integerValue()
	if !isInteger || playerID <= 0 {
		return nil
	}
	path.pushField("hero")
	path.pushField("player_id")
	playerKey := strconv.FormatInt(playerID, 10)
	if _, known := attributes.field(playerKey); !known {
		return newError(RuleSemantic, path.String(), "player %d has no hero_collect_attr entry", playerID)
	}
	if _, known := bookCounts.field(playerKey); !known {
		return newError(RuleSemantic, path.String(), "player %d has no zhuge_book_skill_num entry", playerID)
	}
	path.pop()
	path.pop()
	return nil
}

func checkQueueTargets(entry *value, path *pathBuffer, fighterKeys map[string]struct{}) *Error {
	targets, present := entry.field("targets")
	if !present || targets.kind != kindArrayValue {
		return nil
	}
	path.pushField("targets")
	for position, target := range targets.elements {
		path.pushIndex(position)
		if _, known := fighterKeys[target.stringValue()]; !known {
			return newError(RuleSemantic, path.String(), "%q is not a fighter key", target.stringValue())
		}
		path.pop()
	}
	path.pop()
	return nil
}

func checkQueueUnits(entry *value, fighterKey string, path *pathBuffer, fighterKeys map[string]struct{}) *Error {
	if moveUnit, present := entry.field("unit"); present {
		if nested, present := moveUnit.field("units"); present && nested.kind == kindArrayValue {
			path.pushField("unit")
			path.pushField("units")
			for position, unit := range nested.elements {
				path.pushIndex(position)
				if failure := checkUnitSemantics(unit, fighterKey, path, fighterKeys); failure != nil {
					return failure
				}
				path.pop()
			}
			path.pop()
			path.pop()
		}
	}
	if attackUnits, present := entry.field("units"); present && attackUnits.kind == kindArrayValue {
		path.pushField("units")
		for position, unit := range attackUnits.elements {
			path.pushIndex(position)
			if failure := checkUnitSemantics(unit, fighterKey, path, fighterKeys); failure != nil {
				return failure
			}
			path.pop()
		}
		path.pop()
	}
	return nil
}

func checkUnitSemantics(unit *value, fighterKey string, path *pathBuffer, fighterKeys map[string]struct{}) *Error {
	owner, present := unit.field("fighter")
	if !present {
		return newError(RuleSemantic, path.String()+".fighter", "attack unit owner is missing")
	}
	path.pushField("fighter")
	if owner.stringValue() != fighterKey {
		return newError(RuleSemantic, path.String(), "attack unit owner is not the owning fighter")
	}
	path.pop()
	if initialTarget, present := unit.field("initTarget"); present {
		path.pushField("initTarget")
		if _, known := fighterKeys[initialTarget.stringValue()]; !known {
			return newError(RuleSemantic, path.String(), "%q is not a fighter key", initialTarget.stringValue())
		}
		path.pop()
	}
	resetTargets, present := unit.field("resetTarget")
	if !present || resetTargets.kind != kindObjectValue {
		return nil
	}
	path.pushField("resetTarget")
	for _, resetTarget := range resetTargets.members {
		path.pushField(resetTarget.name)
		if _, known := fighterKeys[resetTarget.value.stringValue()]; !known {
			return newError(RuleSemantic, path.String(), "%q is not a fighter key", resetTarget.value.stringValue())
		}
		path.pop()
	}
	path.pop()
	return nil
}
