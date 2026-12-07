package operatorapi

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	appclientlog "gxb.local/backend/v2/internal/application/clientlog"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	appgmquestion "gxb.local/backend/v2/internal/application/gmquestion"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	appidentity "gxb.local/backend/v2/internal/application/identitylifecycle"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatorcatalog"
	"gxb.local/backend/v2/internal/application/operatorgrant"
	appota "gxb.local/backend/v2/internal/application/otarelease"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	apppublication "gxb.local/backend/v2/internal/application/publication"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/events"
)

// CombatRouteStatusService is the tuning.combat_route.status read.
type CombatRouteStatusService interface {
	Status(context.Context) (appcombat.RouteStatus, error)
}

// CombatRouteStatus adapts the shared combat route status read for the CLI and
// the GUI card (CLIENT_BATTLE_ROUTE_V3 ruling 4, CPO-41).
func CombatRouteStatus(service CombatRouteStatusService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) {
		return service.Status(ctx)
	}
}

// CombatRouteRevisionsService is the tuning.combat_route.revisions read.
type CombatRouteRevisionsService interface {
	List(context.Context, int) (appcombat.RouteRevisionsResult, error)
}

// CombatRouteRevisions adapts the bounded route history read for the CLI and
// the GUI restore list (CPO-41 operator gap I.3 item 2).
func CombatRouteRevisions(service CombatRouteRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit := appcombat.DefaultRouteRevisionLimit
		if rawLimit := values.Get("limit"); rawLimit != "" {
			parsed, err := strconv.Atoi(rawLimit)
			if err != nil || parsed < 1 || parsed > appcombat.MaxRouteRevisionLimit {
				return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", appcombat.MaxRouteRevisionLimit), nil)
			}
			limit = parsed
		}
		return service.List(ctx, limit)
	}
}

// OTAStatusService is the ota.status read.
type OTAStatusService interface {
	Status(context.Context) (appota.Status, error)
}

// OTAStatus adapts ota.status to the read registry.
func OTAStatus(service OTAStatusService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) {
		return service.Status(ctx)
	}
}

// OTAReleaseService is the ota.release read.
type OTAReleaseService interface {
	Exists(context.Context, string) (appota.ReleaseExistence, error)
}

// OTARelease adapts ota.release to the read registry: it answers whether a
// release number exists in any state (L4f fix 2).
func OTARelease(service OTAReleaseService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		version := values.Get("version")
		if version == "" {
			return nil, operator.Refuse(operator.CodeReadInvalid, "version is required", nil)
		}
		return service.Exists(ctx, version)
	}
}

// ServerListService is the server.list read.
type ServerListService interface {
	List(context.Context) (operator.ServerListPage, error)
}

// ServerList adapts server.list to the read registry.
func ServerList(service ServerListService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) {
		return service.List(ctx)
	}
}

// SessionOnlineService is the session.online read.
type SessionOnlineService interface {
	Online(context.Context, operator.OnlineSessionFilter) (operator.OnlineSessionPage, error)
}

// SessionOnline adapts session.online to the read registry.
func SessionOnline(service SessionOnlineService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		filter := operator.OnlineSessionFilter{After: values.Get("after")}
		if rawServer := values.Get("server_id"); rawServer != "" {
			server, err := strconv.ParseInt(rawServer, 10, 64)
			if err != nil || server <= 0 {
				return nil, operator.Refuse(operator.CodeReadInvalid, "server_id must be a positive id", nil)
			}
			filter.ServerID = &server
		}
		if rawLimit := values.Get("limit"); rawLimit != "" {
			limit, err := strconv.Atoi(rawLimit)
			if err != nil {
				return nil, operator.Refuse(operator.CodeReadInvalid, "limit must be a number", nil)
			}
			filter.Limit = limit
		}
		return service.Online(ctx, filter)
	}
}

// PublicationShowService is the publication.show read.
type PublicationShowService interface {
	Show(context.Context, string, int64) (apppublication.ShowReply, error)
}

// PublicationShow adapts publication.show to the read registry.
func PublicationShow(service PublicationShowService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		var serverID int64
		if rawServer := values.Get("server_id"); rawServer != "" {
			parsed, err := strconv.ParseInt(rawServer, 10, 64)
			if err != nil || parsed < 0 {
				return nil, operator.Refuse(operator.CodeReadInvalid, "server_id must be zero or positive", nil)
			}
			serverID = parsed
		}
		return service.Show(ctx, values.Get("family"), serverID)
	}
}

// AuditListService is the operator.audit.list read.
type AuditListService interface {
	List(context.Context, operator.AuditFilter) (operator.AuditPage, error)
}

// AuditList adapts operator.audit.list to the read registry.
func AuditList(service AuditListService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		filter, err := parseAuditFilter(values)
		if err != nil {
			return nil, err
		}
		return service.List(ctx, filter)
	}
}

func parseAuditFilter(values url.Values) (operator.AuditFilter, error) {
	source, err := operator.ParseAuditSource(values.Get("source"))
	if err != nil {
		return operator.AuditFilter{}, err
	}
	var filter operator.AuditFilter
	filter.Source = source
	filter.Module = values.Get("module")
	filter.Principal = values.Get("principal")
	filter.SemanticKey = values.Get("semantic_key")
	from, err := parseAuditTime("from", values.Get("from"))
	if err != nil {
		return operator.AuditFilter{}, err
	}
	to, err := parseAuditTime("to", values.Get("to"))
	if err != nil {
		return operator.AuditFilter{}, err
	}
	filter.From, filter.To = from, to
	if rawLimit := values.Get("limit"); rawLimit != "" {
		limit, err := strconv.Atoi(rawLimit)
		if err != nil {
			return operator.AuditFilter{}, operator.Refuse(operator.CodeReadInvalid, "limit must be a number", nil)
		}
		filter.Limit = limit
	}
	if rawCursor := values.Get("cursor"); rawCursor != "" {
		if filter.Source == operator.AuditSourceAdmin {
			cursor, cursorErr := operator.ParseAdminAuditCursor(rawCursor)
			if cursorErr != nil {
				return operator.AuditFilter{}, cursorErr
			}
			filter.AdminCursor = cursor
		} else {
			cursor, cursorErr := operator.ParseAuditCursor(rawCursor)
			if cursorErr != nil {
				return operator.AuditFilter{}, cursorErr
			}
			filter.Cursor = cursor
		}
	}
	return operator.NormalizeAuditFilter(filter)
}

func parseAuditTime(name, text string) (*time.Time, error) {
	if text == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("%s must be RFC3339: %v", name, err), nil)
	}
	return &parsed, nil
}

// EventsListService is the events.list read.
type EventsListService interface {
	List(context.Context, appevents.OccurrenceFilter) (appevents.OccurrencePage, error)
}

// EventsList adapts events.list to the read registry (I11A_EVENTS_V1 ruling 11).
func EventsList(service EventsListService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		filter, err := parseEventsFilter(values)
		if err != nil {
			return nil, err
		}
		return service.List(ctx, filter)
	}
}

// EventsAssetStatus serves the generated per-activity asset status (G40); an
// activity the generated file does not carry answers UNKNOWN, never a guessed
// verdict.
func EventsAssetStatus() Read {
	return func(_ context.Context, values url.Values) (any, error) {
		raw := values.Get("activity_id")
		if raw == "" {
			return eventscontent.AssetStatusAll()
		}
		activityID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || activityID <= 0 {
			return nil, operator.Refuse(operator.CodeReadInvalid, "activity_id must be a positive id", nil)
		}
		return eventscontent.AssetStatus(activityID)
	}
}

// RedeemListService is the redeem.list read.
type RedeemListService interface {
	List(context.Context, string, int) (appi5.RedeemPage, error)
}

// RedeemList adapts redeem.list to the read registry (bounded to 200 rows).
func RedeemList(service RedeemListService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit := 0
		if rawLimit := values.Get("limit"); rawLimit != "" {
			parsed, err := strconv.Atoi(rawLimit)
			if err != nil || parsed < 1 || parsed > appi5.MaxRedeemListLimit {
				return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", appi5.MaxRedeemListLimit), nil)
			}
			limit = parsed
		}
		return service.List(ctx, values.Get("after"), limit)
	}
}

// CatalogSearch adapts catalog.search to the shared operator catalogue
// (I11A_OPERATOR_COMMANDS_V1 ruling 9).
func CatalogSearch(document operatorcatalog.Document) Read {
	return func(_ context.Context, values url.Values) (any, error) {
		filter := operatorcatalog.SearchFilter{Kind: values.Get("kind"), Query: values.Get("query"), After: values.Get("after")}
		if rawRarity := values.Get("rarity"); rawRarity != "" {
			rarity, err := strconv.ParseInt(rawRarity, 10, 64)
			if err != nil || rarity < 1 || rarity > 6 {
				return nil, operator.Refuse(operator.CodeReadInvalid, "rarity must be between 1 and 6", nil)
			}
			filter.Rarity = &rarity
		}
		if rawCategory := values.Get("category"); rawCategory != "" {
			category, err := strconv.ParseInt(rawCategory, 10, 64)
			if err != nil || category < 0 {
				return nil, operator.Refuse(operator.CodeReadInvalid, "category must be a non-negative item type", nil)
			}
			filter.Category = &category
		}
		if rawSubType := values.Get("sub_type"); rawSubType != "" {
			subType, err := strconv.ParseInt(rawSubType, 10, 64)
			if err != nil || subType < 0 {
				return nil, operator.Refuse(operator.CodeReadInvalid, "sub_type must be a non-negative client item subtype", nil)
			}
			filter.SubType = &subType
		}
		if rawLimit := values.Get("limit"); rawLimit != "" {
			limit, err := strconv.Atoi(rawLimit)
			if err != nil || limit < 1 || limit > operatorcatalog.MaxSearchLimit {
				return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", operatorcatalog.MaxSearchLimit), nil)
			}
			filter.Limit = limit
		}
		page, err := document.Search(filter)
		if err != nil {
			return nil, operator.Refuse(operator.CodeReadInvalid, err.Error(), nil)
		}
		return page, nil
	}
}

// BulkShowService is the operator.bulk.show read.
type BulkShowService interface {
	Show(context.Context, string) (operatorgrant.BulkProgress, error)
}

// BulkShow adapts operator.bulk.show to the read registry.
func BulkShow(service BulkShowService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		semanticKey := values.Get("semantic_key")
		if semanticKey == "" {
			return nil, operator.Refuse(operator.CodeReadInvalid, "semantic_key is required", nil)
		}
		return service.Show(ctx, semanticKey)
	}
}

// GMInboxService is the gm.list read.
type GMInboxService interface {
	Inbox(context.Context, appgmquestion.InboxFilter) (appgmquestion.InboxPage, error)
}

// GMList adapts gm.list to the read registry: filters are parsed here, the
// owner applies them in one bounded read-only transaction.
func GMList(service GMInboxService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		filter := appgmquestion.InboxFilter{Status: values.Get("status")}
		if rawServer := values.Get("server_id"); rawServer != "" {
			server, err := strconv.ParseInt(rawServer, 10, 64)
			if err != nil || server <= 0 {
				return nil, operator.Refuse(operator.CodeReadInvalid, "server_id must be a positive id", nil)
			}
			filter.ServerID = server
		}
		if rawPlayer := values.Get("player_id"); rawPlayer != "" {
			player, err := strconv.ParseInt(rawPlayer, 10, 64)
			if err != nil || player <= 0 {
				return nil, operator.Refuse(operator.CodeReadInvalid, "player_id must be a positive id", nil)
			}
			filter.PlayerID = player
		}
		if rawLimit := values.Get("limit"); rawLimit != "" {
			limit, err := strconv.Atoi(rawLimit)
			if err != nil {
				return nil, operator.Refuse(operator.CodeReadInvalid, "limit must be a number", nil)
			}
			filter.Limit = limit
		}
		if rawCursor := values.Get("cursor"); rawCursor != "" {
			cursor, err := appgmquestion.ParseInboxCursor(rawCursor)
			if err != nil {
				return nil, err
			}
			filter.Cursor = cursor
		}
		return service.Inbox(ctx, filter)
	}
}

// PlayerFindService is the player.find read.
type PlayerFindService interface {
	Find(context.Context, playerdirectory.OperatorFind) (operator.PlayerFindPage, error)
}

// PlayerFind adapts player.find to the read registry.
func PlayerFind(service PlayerFindService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		filter := playerdirectory.OperatorFind{UID: values.Get("uid"), NamePrefix: values.Get("name_prefix")}
		if rawServer := values.Get("server_id"); rawServer != "" {
			server, err := strconv.ParseInt(rawServer, 10, 64)
			if err != nil || server <= 0 {
				return nil, operator.Refuse(operator.CodeReadInvalid, "server_id must be a positive id", nil)
			}
			filter.ServerID = &server
		}
		if rawLimit := values.Get("limit"); rawLimit != "" {
			limit, err := strconv.Atoi(rawLimit)
			if err != nil {
				return nil, operator.Refuse(operator.CodeReadInvalid, "limit must be a number", nil)
			}
			filter.Limit = limit
		}
		return service.Find(ctx, filter)
	}
}

// PlayerSummaryService is the player.summary read.
type PlayerSummaryService interface {
	Summary(context.Context, int64) (operator.PlayerSummary, error)
}

// PlayerSummary adapts player.summary to the read registry.
func PlayerSummary(service PlayerSummaryService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		playerID, err := strconv.ParseInt(values.Get("player_id"), 10, 64)
		if err != nil || playerID <= 0 {
			return nil, operator.Refuse(operator.CodeReadInvalid, "player_id must be a positive id", nil)
		}
		return service.Summary(ctx, playerID)
	}
}

// PlayerHeroesService is the player.heroes read.
type PlayerHeroesService interface {
	Read(context.Context, int64) (operator.PlayerHeroes, error)
}

// PlayerHeroes adapts player.heroes to the read registry.
func PlayerHeroes(service PlayerHeroesService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		playerID, err := strconv.ParseInt(values.Get("player_id"), 10, 64)
		if err != nil || playerID <= 0 {
			return nil, operator.Refuse(operator.CodeReadInvalid, "player_id must be a positive id", nil)
		}
		return service.Read(ctx, playerID)
	}
}

// PlayerInventoryService is the player.inventory read.
type PlayerInventoryService interface {
	Read(context.Context, int64) (operator.PlayerInventory, error)
}

// PlayerInventory adapts player.inventory to the read registry.
func PlayerInventory(service PlayerInventoryService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		playerID, err := strconv.ParseInt(values.Get("player_id"), 10, 64)
		if err != nil || playerID <= 0 {
			return nil, operator.Refuse(operator.CodeReadInvalid, "player_id must be a positive id", nil)
		}
		return service.Read(ctx, playerID)
	}
}

// AccountsLoginsService is the accounts.logins read.
type AccountsLoginsService interface {
	Logins(context.Context, appidentity.SDKLoginFilter) (appidentity.SDKLoginPage, error)
}

// AccountsLogins adapts accounts.logins to the read registry.
func AccountsLogins(service AccountsLoginsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		filter := appidentity.SDKLoginFilter{Search: values.Get("login"), After: values.Get("cursor")}
		if rawLimit := values.Get("limit"); rawLimit != "" {
			limit, err := strconv.Atoi(rawLimit)
			if err != nil {
				return nil, operator.Refuse(operator.CodeReadInvalid, "limit must be a number", nil)
			}
			filter.Limit = limit
		}
		return service.Logins(ctx, filter)
	}
}

func parseEventsFilter(values url.Values) (appevents.OccurrenceFilter, error) {
	var filter appevents.OccurrenceFilter
	if rawServer := values.Get("server"); rawServer != "" {
		server, err := strconv.ParseInt(rawServer, 10, 64)
		if err != nil || server <= 0 {
			return appevents.OccurrenceFilter{}, operator.Refuse(operator.CodeReadInvalid, "server must be a positive logical server id", nil)
		}
		filter.LogicalServerID = server
	}
	if rawState := values.Get("state"); rawState != "" {
		phase := events.Phase(rawState)
		switch phase {
		case events.PhaseScheduled, events.PhaseRunning, events.PhaseClaimWindow, events.PhaseEnded, events.PhaseArchived, events.PhaseCancelled:
			filter.Phase = &phase
		default:
			return appevents.OccurrenceFilter{}, operator.Refuse(operator.CodeReadInvalid, "state is not an event lifecycle state", nil)
		}
	}
	from, err := parseAuditTime("from", values.Get("from"))
	if err != nil {
		return appevents.OccurrenceFilter{}, err
	}
	to, err := parseAuditTime("to", values.Get("to"))
	if err != nil {
		return appevents.OccurrenceFilter{}, err
	}
	filter.From, filter.To = from, to
	if rawLimit := values.Get("limit"); rawLimit != "" {
		limit, err := strconv.Atoi(rawLimit)
		if err != nil {
			return appevents.OccurrenceFilter{}, operator.Refuse(operator.CodeReadInvalid, "limit must be a number", nil)
		}
		if limit < 1 || limit > appevents.MaxListLimit {
			return appevents.OccurrenceFilter{}, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", appevents.MaxListLimit), nil)
		}
		filter.Limit = limit
	}
	if rawCursor := values.Get("cursor"); rawCursor != "" {
		cursor, err := appevents.ParseOccurrenceCursor(rawCursor)
		if err != nil {
			return appevents.OccurrenceFilter{}, operator.Refuse(operator.CodeReadInvalid, err.Error(), nil)
		}
		filter.Cursor = cursor
	}
	return filter, nil
}

// LogsTimelineService answers logs.timeline from the client log journal.
type LogsTimelineService interface {
	Timeline(context.Context, appclientlog.JournalFilter) (appclientlog.JournalPage, error)
}

// LogsTimeline adapts logs.timeline to the read registry (C1d).
func LogsTimeline(service LogsTimelineService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		filter, err := parseJournalFilter(values)
		if err != nil {
			return nil, err
		}
		return service.Timeline(ctx, filter)
	}
}

// LogsTailService answers logs.tail from the client log journal.
type LogsTailService interface {
	Tail(context.Context, appclientlog.JournalFilter) (appclientlog.JournalTail, error)
}

// LogsTail adapts logs.tail to the read registry (C2 live view).
func LogsTail(service LogsTailService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		filter, err := parseJournalFilter(values)
		if err != nil {
			return nil, err
		}
		if rawCursor := values.Get("after_cursor"); rawCursor != "" {
			cursor, err := appclientlog.ParseJournalCursor(rawCursor)
			if err != nil {
				return nil, err
			}
			filter.Cursor = cursor
		}
		outcomes, err := appclientlog.OutcomesForLevel(values.Get("level"))
		if err != nil {
			return nil, err
		}
		filter.Outcomes = outcomes
		return service.Tail(ctx, filter)
	}
}

func parseJournalFilter(values url.Values) (appclientlog.JournalFilter, error) {
	var filter appclientlog.JournalFilter
	filter.AccountUID = values.Get("uid")
	if rawPlayer := values.Get("player_id"); rawPlayer != "" {
		playerID, err := strconv.ParseInt(rawPlayer, 10, 64)
		if err != nil || playerID <= 0 {
			return appclientlog.JournalFilter{}, operator.Refuse(operator.CodeReadInvalid, "player_id must be a positive id", nil)
		}
		filter.PlayerID = playerID
	}
	from, err := parseAuditTime("from", values.Get("from"))
	if err != nil {
		return appclientlog.JournalFilter{}, err
	}
	to, err := parseAuditTime("to", values.Get("to"))
	if err != nil {
		return appclientlog.JournalFilter{}, err
	}
	filter.From, filter.To = from, to
	if outcome := values.Get("outcome"); outcome != "" {
		switch outcome {
		case "OK", "CLIENT_ERROR", "SERVER_ERROR", "UNKNOWN_MID", "UNDECODABLE", "INACTIVE_MODE":
			filter.Outcomes = []string{outcome}
		default:
			return appclientlog.JournalFilter{}, operator.Refuse(operator.CodeReadInvalid, "outcome is not a journal outcome", nil)
		}
	} else if level := values.Get("level"); level != "" {
		outcomes, err := appclientlog.OutcomesForLevel(level)
		if err != nil {
			return appclientlog.JournalFilter{}, err
		}
		filter.Outcomes = outcomes
	}
	if rawMID := values.Get("mid"); rawMID != "" {
		mid, err := strconv.Atoi(rawMID)
		if err != nil || mid < 0 || mid > 65535 {
			return appclientlog.JournalFilter{}, operator.Refuse(operator.CodeReadInvalid, "mid must be between 0 and 65535", nil)
		}
		filter.MID = mid
	}
	if rawLimit := values.Get("limit"); rawLimit != "" {
		limit, err := strconv.Atoi(rawLimit)
		if err != nil || limit < 1 || limit > appclientlog.MaxJournalLimit {
			return appclientlog.JournalFilter{}, operator.Refuse(operator.CodeReadInvalid, "limit must be between 1 and 200", nil)
		}
		filter.Limit = limit
	}
	if rawCursor := values.Get("cursor"); rawCursor != "" {
		cursor, err := appclientlog.ParseJournalCursor(rawCursor)
		if err != nil {
			return appclientlog.JournalFilter{}, err
		}
		filter.Cursor = cursor
	}
	return filter, nil
}

// GuildListService is the guild.list read.
type GuildListService interface {
	List(context.Context, int64, string, int) (operator.GuildListPage, error)
}

// GuildList adapts guild.list to the read registry.
func GuildList(service GuildListService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		server, err := strconv.ParseInt(values.Get("server"), 10, 64)
		if err != nil || server <= 0 {
			return nil, operator.Refuse(operator.CodeReadInvalid, "server must be a positive id", nil)
		}
		page := 1
		if rawPage := values.Get("page"); rawPage != "" {
			page, err = strconv.Atoi(rawPage)
			if err != nil || page < 1 {
				return nil, operator.Refuse(operator.CodeReadInvalid, "page must be a positive number", nil)
			}
		}
		return service.List(ctx, server, values.Get("search"), page)
	}
}
