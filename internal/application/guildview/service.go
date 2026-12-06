package guildview

import (
	"context"
	"errors"
	"sort"

	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/application/socialpresence"
	"gxb.local/backend/v2/internal/domain/guild"
	"gxb.local/backend/v2/internal/domain/identity"
)

var (
	ErrUnavailable = errors.New("guild view unavailable")
	ErrForbidden   = errors.New("guild view forbidden")
)

type Store interface {
	ReadGuild(context.Context, guild.ID) (guild.Guild, bool, error)
	ReadUnfoldedActivity(context.Context, guild.ID) (int64, error)
	ReadPlayerActivity(context.Context, identity.PlayerID, int64) (guild.PlayerActivity, error)
	ReadSevenDayActivity(context.Context, []identity.PlayerID, int64) (map[identity.PlayerID]int64, error)
	ReadGuildThreeDayActivity(context.Context, guild.ID, int64) (int64, error)
	ListActivityBoard(context.Context, identity.LogicalServerID, int64, int64) ([]guild.ActivityBoardRow, error)
	ActivityRankOf(context.Context, identity.LogicalServerID, int64, guild.ID) (int64, error)
	ReadMembership(context.Context, identity.PlayerID) (guild.Membership, bool, error)
	ListMemberships(context.Context, guild.ID) ([]guild.Membership, error)
	ListGuilds(context.Context, identity.LogicalServerID, int) ([]guild.Guild, error)
	ListGuildApplications(context.Context, guild.ID) ([]guild.Application, error)
	ListPlayerApplications(context.Context, identity.PlayerID) ([]guild.Application, error)
}

type PresenceReader interface {
	ReadMany(context.Context, []identity.PlayerID) (map[identity.PlayerID]socialpresence.Observation, error)
}

// CampaignChallenges is the Guild Campaign member-day read (I9-9C C15).
type CampaignChallenges interface {
	CopyChallengeTimes(context.Context, []identity.PlayerID, int64) (map[identity.PlayerID]int64, error)
}

type Service struct {
	Store     Store
	Directory playerdirectory.Reader
	Presence  PresenceReader
	Campaign  CampaignChallenges
	// Day is the caller's game day (modes.Day). Activity reads are day-scoped.
	Day func(context.Context) (int64, error)
}

func (s Service) validateStore() error {
	if s.Store == nil {
		return ErrUnavailable
	}
	return nil
}

func (s Service) validateDirectory() error {
	if err := s.validateStore(); err != nil {
		return err
	}
	if s.Directory == nil {
		return ErrUnavailable
	}
	return nil
}
func (s Service) validateMembers() error {
	if err := s.validateDirectory(); err != nil {
		return err
	}
	if s.Presence == nil {
		return ErrUnavailable
	}
	return nil
}

type GuildInfo struct {
	GuildID         int64
	Icon            int64
	IconFrame       int64
	Name            string
	Description     string
	ApplyType       int16
	MinAllowLevel   int64
	Vitality        int64
	ThreeHuoyue     int64
	GuildRank       int64
	MemberNum       int64
	GuildLeader     int64
	GuildLeaderName string
}
type Member struct {
	PlayerID          int64
	Name              string
	Level             int64
	AvatarID          int64
	AvatarFrameID     int64
	ConquerLevel      int64
	ConquerLoopID     int64
	Role              int16
	JoinTime          int64
	LastTime          int64
	SevenVitality     int64
	CopyChallengeTime int64
}
type Applicant struct {
	PlayerID      int64
	Name          string
	Level         int64
	AvatarID      int64
	AvatarFrameID int64
	ConquerLevel  int64
	ConquerLoopID int64
}
type SelfGuild struct {
	GuildInfo   GuildInfo
	SelfRole    int16
	JoinTime    int64
	MemberNum   int64
	TodayHuoyue int64
	HuoyueNum   int64
}

func (s Service) profile(ctx context.Context, pid identity.PlayerID) (playerdirectory.Profile, error) {
	p, ok, err := s.Directory.Profile(ctx, pid)
	if err != nil {
		return playerdirectory.Profile{}, err
	}
	if !ok {
		return playerdirectory.Profile{}, playerdirectory.ErrProfileNotFound
	}
	return p, nil
}
func (s Service) day(ctx context.Context) (int64, error) {
	if s.Day == nil {
		return 0, ErrUnavailable
	}
	return s.Day(ctx)
}
func (s Service) guildInfo(ctx context.Context, g guild.Guild, members []guild.Membership) (GuildInfo, error) {
	unfolded, err := s.Store.ReadUnfoldedActivity(ctx, g.ID)
	if err != nil {
		return GuildInfo{}, err
	}
	day, err := s.day(ctx)
	if err != nil {
		return GuildInfo{}, err
	}
	threeDay, err := s.Store.ReadGuildThreeDayActivity(ctx, g.ID, day)
	if err != nil {
		return GuildInfo{}, err
	}
	out := GuildInfo{GuildID: int64(g.ID), Icon: g.Icon, IconFrame: g.IconFrame, Name: g.Name, Description: g.Description, ApplyType: int16(g.ApplyType), MinAllowLevel: g.MinAllowLevel, Vitality: guild.ActivityBalance(g.Vitality, unfolded), ThreeHuoyue: threeDay, MemberNum: int64(len(members))}
	for _, m := range members {
		if m.Role == guild.Leader {
			p, err := s.profile(ctx, m.PlayerID)
			if err != nil {
				return GuildInfo{}, err
			}
			out.GuildLeader = int64(m.PlayerID)
			out.GuildLeaderName = p.Name
			break
		}
	}
	return out, nil
}
func (s Service) GuildInfo(ctx context.Context, actor identity.ActorContext, gid guild.ID) (GuildInfo, bool, error) {
	if err := s.validateDirectory(); err != nil {
		return GuildInfo{}, false, err
	}
	g, ok, err := s.Store.ReadGuild(ctx, gid)
	if err != nil || !ok {
		return GuildInfo{}, ok, err
	}
	if g.RetiredAt != nil || g.LogicalServerID != actor.LogicalServerID {
		return GuildInfo{}, false, nil
	}
	ms, err := s.Store.ListMemberships(ctx, gid)
	if err != nil {
		return GuildInfo{}, false, err
	}
	out, err := s.guildInfo(ctx, g, ms)
	return out, err == nil, err
}
func (s Service) Self(ctx context.Context, actor identity.ActorContext) (SelfGuild, bool, error) {
	if err := s.validateDirectory(); err != nil {
		return SelfGuild{}, false, err
	}
	m, ok, err := s.Store.ReadMembership(ctx, actor.PlayerID)
	if err != nil || !ok {
		return SelfGuild{}, false, err
	}
	g, ok, err := s.Store.ReadGuild(ctx, m.GuildID)
	if err != nil || !ok {
		return SelfGuild{}, false, err
	}
	if g.RetiredAt != nil || g.LogicalServerID != actor.LogicalServerID {
		return SelfGuild{}, false, nil
	}
	ms, err := s.Store.ListMemberships(ctx, g.ID)
	if err != nil {
		return SelfGuild{}, false, err
	}
	info, err := s.guildInfo(ctx, g, ms)
	if err != nil {
		return SelfGuild{}, false, err
	}
	day, err := s.day(ctx)
	if err != nil {
		return SelfGuild{}, false, err
	}
	activity, err := s.Store.ReadPlayerActivity(ctx, actor.PlayerID, day)
	if err != nil {
		return SelfGuild{}, false, err
	}
	return SelfGuild{GuildInfo: info, SelfRole: int16(m.Role), JoinTime: m.JoinedAt.Unix(), MemberNum: int64(len(ms)), TodayHuoyue: activity.Today, HuoyueNum: activity.Lifetime}, true, nil
}
func (s Service) Members(ctx context.Context, actor identity.ActorContext) (GuildInfo, []Member, error) {
	if err := s.validateMembers(); err != nil {
		return GuildInfo{}, nil, err
	}
	self, ok, err := s.Self(ctx, actor)
	if err != nil {
		return GuildInfo{}, nil, err
	}
	if !ok {
		return GuildInfo{}, nil, ErrForbidden
	}
	ms, err := s.Store.ListMemberships(ctx, guild.ID(self.GuildInfo.GuildID))
	if err != nil {
		return GuildInfo{}, nil, err
	}
	playerIDs := make([]identity.PlayerID, 0, len(ms))
	for _, m := range ms {
		playerIDs = append(playerIDs, m.PlayerID)
	}
	presence, err := s.Presence.ReadMany(ctx, playerIDs)
	if err != nil {
		return GuildInfo{}, nil, err
	}
	day, err := s.day(ctx)
	if err != nil {
		return GuildInfo{}, nil, err
	}
	sevenDay, err := s.Store.ReadSevenDayActivity(ctx, playerIDs, day)
	if err != nil {
		return GuildInfo{}, nil, err
	}
	challenges := map[identity.PlayerID]int64{}
	if s.Campaign != nil {
		if challenges, err = s.Campaign.CopyChallengeTimes(ctx, playerIDs, day); err != nil {
			return GuildInfo{}, nil, err
		}
	}
	out := make([]Member, 0, len(ms))
	for _, m := range ms {
		p, err := s.profile(ctx, m.PlayerID)
		if err != nil {
			return GuildInfo{}, nil, err
		}
		obs, ok := presence[m.PlayerID]
		if !ok || obs.PlayerID != m.PlayerID {
			return GuildInfo{}, nil, ErrUnavailable
		}
		lastTime := int64(0)
		if obs.IsOnline && obs.LatestConnectedAt != nil {
			lastTime = obs.LatestConnectedAt.Unix()
		} else if obs.LastSeenAt != nil {
			lastTime = obs.LastSeenAt.Unix()
		}
		out = append(out, Member{PlayerID: int64(m.PlayerID), Name: p.Name, Level: p.Level, AvatarID: p.AvatarID, AvatarFrameID: p.AvatarFrameID, ConquerLevel: p.ConquerLevel, ConquerLoopID: p.ConquerLoopID, Role: int16(m.Role), JoinTime: m.JoinedAt.Unix(), LastTime: lastTime, SevenVitality: sevenDay[m.PlayerID], CopyChallengeTime: challenges[m.PlayerID]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PlayerID < out[j].PlayerID })
	return self.GuildInfo, out, nil
}
func (s Service) Guilds(ctx context.Context, actor identity.ActorContext, limit int) ([]GuildInfo, error) {
	if err := s.validateDirectory(); err != nil {
		return nil, err
	}
	gs, err := s.Store.ListGuilds(ctx, actor.LogicalServerID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]GuildInfo, 0, len(gs))
	for _, g := range gs {
		ms, err := s.Store.ListMemberships(ctx, g.ID)
		if err != nil {
			return nil, err
		}
		info, err := s.guildInfo(ctx, g, ms)
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].GuildID < out[j].GuildID })
	return out, nil
}
func (s Service) Applicants(ctx context.Context, actor identity.ActorContext) ([]Applicant, error) {
	self, ok, err := s.Self(ctx, actor)
	if err != nil {
		return nil, err
	}
	if !ok || self.SelfRole == int16(guild.Member) {
		return nil, ErrForbidden
	}
	apps, err := s.Store.ListGuildApplications(ctx, guild.ID(self.GuildInfo.GuildID))
	if err != nil {
		return nil, err
	}
	out := make([]Applicant, 0, len(apps))
	for _, a := range apps {
		p, err := s.profile(ctx, a.PlayerID)
		if err != nil {
			return nil, err
		}
		out = append(out, Applicant{PlayerID: int64(a.PlayerID), Name: p.Name, Level: p.Level, AvatarID: p.AvatarID, AvatarFrameID: p.AvatarFrameID, ConquerLevel: p.ConquerLevel, ConquerLoopID: p.ConquerLoopID})
	}
	return out, nil
}
func (s Service) PlayerApplications(ctx context.Context, actor identity.ActorContext) ([]GuildInfo, error) {
	if err := s.validateDirectory(); err != nil {
		return nil, err
	}
	apps, err := s.Store.ListPlayerApplications(ctx, actor.PlayerID)
	if err != nil {
		return nil, err
	}
	out := make([]GuildInfo, 0, len(apps))
	seen := map[guild.ID]struct{}{}
	for _, a := range apps {
		if _, ok := seen[a.GuildID]; ok {
			continue
		}
		seen[a.GuildID] = struct{}{}
		info, ok, err := s.GuildInfo(ctx, actor, a.GuildID)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, info)
		}
	}
	return out, nil
}

func (s Service) GuildForPlayer(ctx context.Context, actor identity.ActorContext, pid identity.PlayerID) (GuildInfo, bool, error) {
	if err := s.validateDirectory(); err != nil {
		return GuildInfo{}, false, err
	}
	if !pid.Valid() {
		return GuildInfo{}, false, nil
	}
	m, ok, err := s.Store.ReadMembership(ctx, pid)
	if err != nil || !ok {
		return GuildInfo{}, false, err
	}
	out, ok, err := s.GuildInfo(ctx, actor, m.GuildID)
	if err != nil || !ok {
		return out, ok, err
	}
	day, err := s.day(ctx)
	if err != nil {
		return GuildInfo{}, false, err
	}
	rank, err := s.Store.ActivityRankOf(ctx, actor.LogicalServerID, day, m.GuildID)
	if err != nil {
		return GuildInfo{}, false, err
	}
	out.GuildRank = rank
	return out, true, nil
}

func (s Service) Other(ctx context.Context, actor identity.ActorContext, gid guild.ID) (SelfGuild, bool, error) {
	info, ok, err := s.GuildInfo(ctx, actor, gid)
	if err != nil || !ok {
		return SelfGuild{}, ok, err
	}
	return SelfGuild{GuildInfo: info, SelfRole: int16(guild.Member), JoinTime: 0, MemberNum: info.MemberNum}, true, nil
}

func (s Service) GuildRoom(ctx context.Context, actor identity.ActorContext) (int64, bool, error) {
	if err := s.validateStore(); err != nil {
		return 0, false, err
	}
	m, ok, err := s.Store.ReadMembership(ctx, actor.PlayerID)
	if err != nil || !ok {
		return 0, false, err
	}
	g, ok, err := s.Store.ReadGuild(ctx, m.GuildID)
	if err != nil || !ok {
		return 0, false, err
	}
	if g.RetiredAt != nil || g.LogicalServerID != actor.LogicalServerID {
		return 0, false, nil
	}
	return int64(g.ID), true, nil
}

// OperatorGuildRow is one guild.list row (M6). Leader is the leader player id;
// the operator read joins its name through the player directory. ActivityPoints
// is the huoyue the client's guild window shows (I9_GUILD_ACTIVITY_V1 C4).
type OperatorGuildRow struct {
	GuildID        int64
	Name           string
	Level          int64
	Members        int64
	Leader         int64
	ActivityPoints int64
}

// GuildRank is one guild on the LOAD_RANK_LIST type 4 board (C12).
type GuildRank struct {
	Rank   int64
	Guild  guild.ActivityBoardRow
	Leader string
}

// ActivityRankList is the guild activity board, derived on read and bounded by
// limit. The player ranking owner is never extended with guild state.
func (s Service) ActivityRankList(ctx context.Context, actor identity.ActorContext, limit int64) ([]GuildRank, int64, error) {
	if err := s.validateDirectory(); err != nil {
		return nil, 0, err
	}
	day, err := s.day(ctx)
	if err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	rows, err := s.Store.ListActivityBoard(ctx, actor.LogicalServerID, day, limit)
	if err != nil {
		return nil, 0, err
	}
	own, ownMember, err := s.Store.ReadMembership(ctx, actor.PlayerID)
	if err != nil {
		return nil, 0, err
	}
	out := make([]GuildRank, 0, len(rows))
	var mine int64
	for index, row := range rows {
		ms, err := s.Store.ListMemberships(ctx, guild.ID(row.GuildID))
		if err != nil {
			return nil, 0, err
		}
		var leaderName string
		for _, m := range ms {
			if m.Role != guild.Leader {
				continue
			}
			p, err := s.profile(ctx, m.PlayerID)
			if err != nil {
				return nil, 0, err
			}
			leaderName = p.Name
			break
		}
		out = append(out, GuildRank{Rank: int64(index + 1), Guild: row, Leader: leaderName})
		if ownMember && own.GuildID == guild.ID(row.GuildID) {
			mine = int64(index + 1)
		}
	}
	if mine == 0 && ownMember && own.GuildID != 0 {
		mine, err = s.Store.ActivityRankOf(ctx, actor.LogicalServerID, day, own.GuildID)
		if err != nil {
			return nil, 0, err
		}
	}
	return out, mine, nil
}
