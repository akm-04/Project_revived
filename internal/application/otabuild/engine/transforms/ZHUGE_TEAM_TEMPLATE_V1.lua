-- I11A_EVENT_ZHUGE_V1 section 5: event 1109's forest team is equalized the way
-- the stock client formats the selected team (ZhugeFestival.formatNewHeros,
-- renewHeroInfo, formatNewPets, renewPetInfo): level 100, colour 16, the four
-- normal skills at 100, the awaken slots only when the hero is awakened, and
-- the plain or awakened equip flag vector. Stars stay as selected: the client
-- only forces five stars for an uncollected (rented) hero or pet.
local function setHeroSkills(hero)
	hero.skillLev_ = {}
	hero.skillLev_[xyd.SKILL_INDEX.Energy] = 100
	hero.skillLev_[xyd.SKILL_INDEX.Green] = 100
	hero.skillLev_[xyd.SKILL_INDEX.Blue] = 100
	hero.skillLev_[xyd.SKILL_INDEX.Purple] = 100
	if hero:isAwaken() then
		hero.skillLev_[xyd.SKILL_INDEX.Awake] = 100
	else
		hero.skillLev_[xyd.SKILL_INDEX.Awake] = false
	end
	if hero:isAwakeTwice() then
		hero.skillLev_[xyd.SKILL_INDEX.AwakeTwice] = 100
	else
		hero.skillLev_[xyd.SKILL_INDEX.AwakeTwice] = false
	end
end

local function formatHero(hero)
	hero.level_ = 100
	hero.color_ = 16
	setHeroSkills(hero)
	hero.equips_ = {}
	local first = 0
	if hero:isHaveAwakenItem() or hero:isAwaken() or hero:isAwakeTwice() then
		first = 1
	end
	for index = 1, 6 do
		hero.equips_[index] = 1
	end
	hero.equips_[1] = first
	hero.fumo_ = { 0, 0, 0, 0, 0, 0 }
	hero.fumoLev_ = { 0, 0, 0, 0, 0, 0 }
	hero.practice_attr_ = { 0, 0, 0 }
end

local function formatPet(pet)
	pet.level_ = 100
	pet.color_ = 16
	pet.skillLev_ = {}
	pet.skillLev_[xyd.SKILL_INDEX.Energy] = 100
	pet.skillLev_[xyd.SKILL_INDEX.Green] = 100
	pet.skillLev_[xyd.SKILL_INDEX.Blue] = 100
	pet.skillLev_[xyd.SKILL_INDEX.Purple] = 100
	if pet:isAwaken() then
		pet.skillLev_[xyd.SKILL_INDEX.Awake] = 100
	else
		pet.skillLev_[xyd.SKILL_INDEX.Awake] = false
	end
	local first = 0
	if pet:isHaveAwakenItem() or pet:isAwaken() then
		first = 1
	end
	pet.equips_ = { first, 1, 1 }
	pet.practice_attr_ = { 0, 0, 0 }
end

return function(fight)
	for _, hero in pairs(fight.herosA) do
		formatHero(hero)
	end
	for _, pet in pairs(fight.petsA) do
		formatPet(pet)
	end
end
