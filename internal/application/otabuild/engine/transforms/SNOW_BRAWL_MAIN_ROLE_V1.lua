-- Activity 1132 (Snow Brawl): mirrors ActivityBattleCreate.lua by spawning
-- both sides' Snowman main-role fighters with isMainRole=true, applying
-- promote_attrs and each side's selected activity_snow_effect buff, and
-- setting isActivity=true so BaseFighter writes is_main_role=1 in the report.
local NormalHero = require("app.model.NormalHero")

local function buildMainRole(spec)
	if not spec or not spec.hero then
		return nil
	end
	local hero = NormalHero.new()
	hero:populate(spec.hero)
	hero.promoteAttrs_ = spec.hero.promote_attrs or {}
	-- Snowman (table_id 70001002) is an ActivityHero with no equip table entry;
	-- guard equip/jinjie lookups and apply ActivityHero.getPromoteAttr.
	function hero:getEquipAttr()
		return 0
	end
	function hero:getJinjieEquipAttr()
		return 0
	end
	function hero:getPromoteAttr(attrType)
		local total = 0
		if self.promoteAttrs_ and next(self.promoteAttrs_) then
			local maxPts = xyd.tables.hero:maxAttrPoint(self:getTableID()) or {}
			local attrs = xyd.tables.hero:promoteAttr(self:getTableID()) or {}
			local stars = xyd.tables.hero:attrStar(self:getTableID()) or {}
			for i = 1, #attrs do
				if attrs[i] == attrType then
					total = (self.promoteAttrs_[i] or 0) / (maxPts[i] or 1) * (stars[i] or 0) * self:getLevel()
					break
				end
			end
		end
		return total
	end
	local origGetAttr = hero.getAttr
	if origGetAttr then
		function hero:getAttr(attrType)
			return (origGetAttr(self, attrType) or 0) + self:getPromoteAttr(attrType)
		end
	end
	local effectID = tonumber(spec.effect_id or 0) or 0
	local buffID = 0
	if effectID > 0 and xyd.tables.activitySnowEffect then
		buffID = tonumber(xyd.tables.activitySnowEffect:buff(effectID) or 0) or 0
	end
	function hero:getEffectBuffID()
		return buffID
	end
	return hero
end

local function spawnMainRole(battle, hero, teamType, flipX)
	local cls = hero:className()
	local fighter = ngx.ctx.battle.requireFighter(cls).new({
		is_arena = battle:isArena(),
	})
	fighter:setIsMainRole(true)
	fighter:populateWithHero(hero)
	fighter:setTeamType(teamType)
	fighter:initModels()
	fighter.fighterModel:addTo(ngx.ctx.battle.playerLayer)
	fighter:getFighterModel():idle()
	if flipX then
		fighter:getFighterModel():flipX(true)
	end
	fighter.fighterModel:initHeaderView(teamType - 1)
	local buffID = tonumber(hero:getEffectBuffID() or 0) or 0
	if buffID > 0 then
		local buffs = battle:newBuffs({ buffID }, fighter, fighter, fighter:getEnergySkillID())
		fighter:addBuffs(buffs)
	end
	return fighter
end

local function sortTeam(team)
	table.sort(team, function(a, b)
		if a:isMainRole() or b:isMainRole() then
			return a:isMainRole() and true or false
		end
		return a:getDistance() < b:getDistance()
	end)
end

local function layoutTeams()
	ngx.ctx.battle.yOrder = {}
	local slotA, offsetA, zA = 1, 0, 9
	for i = 1, #ngx.ctx.battle.teamA do
		local f = ngx.ctx.battle.teamA[i]
		if not f:isDeath() then
			f.fighterIndex = "A|" .. i
			offsetA = f:setFormation(slotA, offsetA, zA)
			f:setFormationDelay(xyd.tables.battleConfig.skillDelayQueue[slotA], xyd.tables.battleConfig.formationWalkQueue[slotA])
			table.insert(ngx.ctx.battle.yOrder, f)
			slotA = slotA + 1
			zA = zA - 2
		end
	end
	local offsetB, zB = 0, 10
	for i = 1, #ngx.ctx.battle.teamB do
		local f = ngx.ctx.battle.teamB[i]
		f.fighterIndex = "B|" .. i
		offsetB = f:setFormation(i, offsetB, zB)
		f:setFormationDelay(xyd.tables.battleConfig.skillDelayQueue[i], xyd.tables.battleConfig.formationWalkQueue[i])
		table.insert(ngx.ctx.battle.yOrder, f)
		zB = zB - 2
	end
end

return function(fight, input)
	local params = input.parameters or {}
	local mainRoleA = buildMainRole(params.main_role_a)
	local mainRoleB = buildMainRole(params.main_role_b)
	assert(mainRoleA ~= nil and mainRoleB ~= nil, "SNOW_BRAWL_MAIN_ROLE_REQUIRED")

	local Report = require("app.scenes.BattleCreateReport")
	local originalNew = Report.new
	Report.new = function(...)
		Report.new = originalNew
		local battle = originalNew(...)
		local origSetup = battle.setupConfig
		battle.setupConfig = function(self)
			origSetup(self)
			ngx.ctx.battle.isActivity = true
		end
		local origReset = battle.resetConfig
		battle.resetConfig = function(self)
			origReset(self)
			ngx.ctx.battle.isActivity = true
		end
		local origSetFormation = battle.setFormation
		local addedA = false
		battle.setFormation = function(self)
			origSetFormation(self)
			if not addedA then
				table.insert(ngx.ctx.battle.teamA, spawnMainRole(self, mainRoleA, xyd.TeamType.A, false))
				addedA = true
			end
			table.insert(ngx.ctx.battle.teamB, spawnMainRole(self, mainRoleB, xyd.TeamType.B, true))
			sortTeam(ngx.ctx.battle.teamA)
			sortTeam(ngx.ctx.battle.teamB)
			layoutTeams()
		end
		return battle
	end
end
