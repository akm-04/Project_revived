-- Owner ruling 2026-12-09: balanced girls get their skills unlocked and levelled.
-- renewHeroInfoAwake/renewPetInfoAwake only raise level_/color_, so the
-- populate-time skillLev_ derivation has to be re-run at the balanced colour.
-- A stronger own girl keeps her own levels ("if your level is beyond it, by
-- your situation").
local SKILLS = { 100, 100, 80, 60, 0, 0 }
local PET_SKILLS = { 100, 100, 80, 60, 0 }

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

return function(fight, input)
	xyd.formatRegionArenaHerosAwake(fight.herosA)
	for _, wave in ipairs(fight.herosB) do
		xyd.formatRegionArenaHerosAwake(wave)
	end
	xyd.formatRegionArenaPetsAwake(fight.petsA)
	xyd.formatRegionArenaPetsAwake(fight.petsB)
	for _, wave in ipairs(fight.herosB) do
		for _, hero in ipairs(wave) do
			raiseHeroSkills(hero)
		end
	end
	for _, hero in ipairs(fight.herosA) do
		raiseHeroSkills(hero)
	end
	for _, pet in pairs(fight.petsA) do
		raisePetSkills(pet)
	end
	for _, pet in pairs(fight.petsB) do
		raisePetSkills(pet)
	end
end
