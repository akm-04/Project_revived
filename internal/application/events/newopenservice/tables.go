// Package newopenservice holds the shipped event 1167 Opening Carnival task
// and milestone table. It depends on the standard library only so the runtime
// module and its tests share one typed row shape.
package newopenservice

// ActivityID is event 1167 NewOpenService (Activities.lua:1828). The
// open_service window resolves to NewOpenServiceWindow for this client.
const ActivityID int64 = 1167

// DayCount is the seven reward tabs; MissionCount is the number of task rows
// in activity_openserver_new.lua; MilestoneCount is the number of reward rows
// in activity_openserver_gift_new.lua.
const (
	DayCount       = 7
	MissionCount   = 35
	MilestoneCount = 5
)

// Mission is one row of data/tables/activity_openserver_new.lua. Requirement
// is the client's req column; for types 12 and 13 it is the campaign node id.
type Mission struct {
	ID          int64
	Day         int64
	Type        int64
	Requirement int64
	GiftID      int64
}

// MilestoneGift is one row of data/tables/activity_openserver_gift_new.lua.
type MilestoneGift struct {
	Index       int64
	Requirement int64
	GiftID      int64
}

// missions is the verbatim 35-row task table in source order.
var missions = [MissionCount]Mission{
	{1001, 1, 10, 1, 90034201},
	{1002, 1, 2, 1, 90034202},
	{1003, 1, 14, 10, 90034203},
	{1004, 1, 1, 30, 90034204},
	{1005, 1, 16, 5, 90034229},
	{2001, 2, 10, 2, 90034205},
	{2002, 2, 5, 50, 90034206},
	{2003, 2, 15, 5, 90034207},
	{2004, 2, 12, 600020, 90034208},
	{2005, 2, 17, 1, 90034230},
	{3001, 3, 10, 3, 90034209},
	{3002, 3, 2, 3, 90034210},
	{3003, 3, 14, 20, 90034211},
	{3004, 3, 3, 3, 90034212},
	{3005, 3, 18, 5, 90034231},
	{4001, 4, 10, 4, 90034213},
	{4002, 4, 5, 100, 90034214},
	{4003, 4, 15, 10, 90034215},
	{4004, 4, 1, 40, 90034216},
	{4005, 4, 19, 1000, 90034232},
	{5001, 5, 10, 5, 90034217},
	{5002, 5, 2, 6, 90034218},
	{5003, 5, 8, 2000, 90034219},
	{5004, 5, 9, 10, 90034220},
	{5005, 5, 20, 3, 90034233},
	{6001, 6, 10, 6, 90034221},
	{6002, 6, 6, 300, 90034222},
	{6003, 6, 15, 20, 90034223},
	{6004, 6, 13, 600028, 90034224},
	{6005, 6, 21, 15, 90034234},
	{7001, 7, 10, 7, 90034225},
	{7002, 7, 9, 20, 90034226},
	{7003, 7, 6, 500, 90034227},
	{7004, 7, 1, 50, 90034228},
	{7005, 7, 7, 1, 90034235},
}

// milestones is the verbatim five-row milestone table in source order.
var milestones = [MilestoneCount]MilestoneGift{
	{1, 7, 90034101},
	{2, 14, 90034102},
	{3, 21, 90034103},
	{4, 28, 90034104},
	{5, 35, 90034105},
}

// Missions returns the task table in source order.
func Missions() []Mission { return missions[:] }

// Milestones returns the milestone table in source order.
func Milestones() []MilestoneGift { return milestones[:] }

// MissionOf returns one task row.
func MissionOf(id int64) (Mission, bool) {
	for _, row := range missions {
		if row.ID == id {
			return row, true
		}
	}
	return Mission{}, false
}

// MilestoneOf returns one milestone row.
func MilestoneOf(index int64) (MilestoneGift, bool) {
	for _, row := range milestones {
		if row.Index == index {
			return row, true
		}
	}
	return MilestoneGift{}, false
}
