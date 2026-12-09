-- I11A_EVENT_LVBU_L3_V1 §1: event 1083's world tournament equalizes both
-- teams the way the stock client formats its Lvbu campus team
-- (LvbuFestival.formatLvbuCampusHeros/renewHeroInfo, LvbuFestival.lua:88-174):
-- level and colour from misc.regionHeroLevel/regionHeroColor (lv 100, red+1),
-- the four normal skills at the level, five equip slots and their enhancement,
-- and five stars. No player-owned hero, gear or pet state enters the fight.
local SKILLS = { 100, 100, 80, 60, 0, 0 }
local EQUIPS = { 0, 1, 1, 1, 1, 1 }
local FUMOS = { 0, 1, 1, 1, 1, 1 }

local function setSkills(hero)
	hero.skillLev_ = {}
	hero.skillLev_[xyd.SKILL_INDEX.Energy] = SKILLS[1] + xyd.SKILL_EXTRA[1]
	if hero.color_ >= xyd.EquipQuality.GREEN then
		hero.skillLev_[xyd.SKILL_INDEX.Green] = SKILLS[2] + xyd.SKILL_EXTRA[2]
	else
		hero.skillLev_[xyd.SKILL_INDEX.Green] = false
	end
	if hero.color_ >= xyd.EquipQuality.BLUE then
		hero.skillLev_[xyd.SKILL_INDEX.Blue] = SKILLS[3] + xyd.SKILL_EXTRA[3]
	else
		hero.skillLev_[xyd.SKILL_INDEX.Blue] = false
	end
	if hero.color_ >= xyd.EquipQuality.PURPLE then
		hero.skillLev_[xyd.SKILL_INDEX.Purple] = SKILLS[4] + xyd.SKILL_EXTRA[4]
	else
		hero.skillLev_[xyd.SKILL_INDEX.Purple] = false
	end
	if hero:isAwaken() then
		hero.skillLev_[xyd.SKILL_INDEX.Awake] = SKILLS[5] + xyd.SKILL_EXTRA[5]
	else
		hero.skillLev_[xyd.SKILL_INDEX.Awake] = false
	end
	if hero:isAwakeTwice() then
		hero.skillLev_[xyd.SKILL_INDEX.AwakeTwice] = SKILLS[6] + xyd.SKILL_EXTRA[6]
	else
		hero.skillLev_[xyd.SKILL_INDEX.AwakeTwice] = false
	end
end

local function format(heroes)
	for _, hero in pairs(heroes) do
		hero.level_ = xyd.tables.misc.regionHeroLevel
		hero.color_ = xyd.tables.misc.regionHeroColor
		hero.equips_ = {}
		for index = 1, 6 do
			hero.equips_[index] = EQUIPS[index]
		end
		hero.fumo_ = {}
		for index = 1, 6 do
			hero.fumo_[index] = FUMOS[index]
		end
		hero.fumoLev_ = {}
		for index = 1, 6 do
			hero.fumoLev_[index] = tonumber(hero:getEquipByIndex(index):getMaxFumoStar())
		end
		hero.practice_attr_ = { 0, 0, 0 }
		setSkills(hero)
		hero:setStar(5)
	end
end

return function(fight)
	format(fight.herosA)
	for _, wave in ipairs(fight.herosB) do
		format(wave)
	end
end
