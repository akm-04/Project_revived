package operatorapi

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"gxb.local/backend/v2/internal/application/operator"
	appworldboss "gxb.local/backend/v2/internal/application/worldboss"
)

// WorldBossCycleHistoryService is the worldboss.cycle.history read.
type WorldBossCycleHistoryService interface {
	History(context.Context, int) (appworldboss.CycleHistoryResult, error)
}

// WorldBossCycleHistory adapts the bounded worldboss cycle history for the CLI
// and the GUI restore list.
func WorldBossCycleHistory(service WorldBossCycleHistoryService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit := appworldboss.DefaultCycleRevisionLimit
		if rawLimit := values.Get("limit"); rawLimit != "" {
			parsed, err := strconv.Atoi(rawLimit)
			if err != nil || parsed < 1 || parsed > appworldboss.MaxCycleRevisionLimit {
				return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", appworldboss.MaxCycleRevisionLimit), nil)
			}
			limit = parsed
		}
		return service.History(ctx, limit)
	}
}
