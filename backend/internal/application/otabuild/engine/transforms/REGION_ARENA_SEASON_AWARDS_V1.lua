-- C5D: applies the frozen season awards after populate, then the client's own
-- balancing (SelectTeamRearenaWindow initOtherHero/willOpen).
local SKILLS = { 100, 100, 80, 60, 0, 0 }
local PET_SKILLS = { 100, 100, 80, 60, 0 }

-- Owner ruling 2026-12-09: balanced girls get their skills unlocked and levelled.
-- renewHeroInfo only raises level_/color_, so the populate-time NormalHero
-- skillLev_ derivation has to be re-run at the balanced colour. A stronger own
-- girl keeps her own levels ("if your level is beyond it, by your situation").
local function raiseHeroSkills(hero)
	local balanced = {}
	for index = 1, #SKILLS do
		balanced[index] = SKILLS[index] + xyd.SKILL_EXTRA[index]
	end
	if not hero:isAwaken() then
		balanced[xyd.SKILL_INDEX.Awake] = false
	end
	if not hero:isAwakeTwice() then
		balanced[xyd.SKILL_INDEX.AwakeTwice] = false
	end
	for index = 1, #SKILLS do
		local own = hero.skillLev_[index]
		if type(own) ~= "number" then
			own = 0
		end
		local target = balanced[index]
		if type(target) == "number" and target > own then
			hero.skillLev_[index] = target
		end
	end
end

-- Pet.populate uses PET_SKILL_EXTRA for slots 1-4 and SKILL_EXTRA for Awake.
local function raisePetSkills(pet)
	local balanced = {}
	for index = 1, #PET_SKILLS do
		balanced[index] = PET_SKILLS[index] + xyd.PET_SKILL_EXTRA[index]
	end
	balanced[xyd.SKILL_INDEX.Awake] = PET_SKILLS[5] + xyd.SKILL_EXTRA[xyd.SKILL_INDEX.Awake]
	if not pet:isAwaken() then
		balanced[xyd.SKILL_INDEX.Awake] = 0
	end
	for index = 1, #PET_SKILLS do
		local own = pet.skillLev_[index] or 0
		if balanced[index] > own then
			pet.skillLev_[index] = balanced[index]
		end
	end
end

local function balance(actors, heroes)
	for i, actor in ipairs(actors) do
		local hero, addStar = heroes[i], actor.transform.arena_add_star or 0
		if addStar > 0 then
			local cap = xyd.isSuperHero(hero) and xyd.SUPER_HERO_TOTAL_STARS or xyd.MAX_STAR_LEVEL
			hero:setStar(math.min(hero:getStar() + addStar, cap))
		end
		if actor.transform.arena_awake == 1 and not hero:isAwaken() then
			hero:setTableID(xyd.tables.hero:afterAwaken(hero:getTableID()))
		end
	end
	xyd.formatRegionArenaHeros(heroes)
	for _, hero in ipairs(heroes) do
		raiseHeroSkills(hero)
	end
end

return function(fight, input)
	balance(input.team_a, fight.herosA)
	for i, wave in ipairs(input.waves_b) do
		balance(wave, fight.herosB[i])
	end
	xyd.formatRegionArenaPets(fight.petsA)
	xyd.formatRegionArenaPets(fight.petsB)
	for _, pet in pairs(fight.petsA) do
		raisePetSkills(pet)
	end
	for _, pet in pairs(fight.petsB) do
		raisePetSkills(pet)
	end
end
