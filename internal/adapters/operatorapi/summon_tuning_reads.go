package operatorapi

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"gxb.local/backend/v2/internal/application/operator"
	appsummon "gxb.local/backend/v2/internal/application/summon"
)

// SummonTuningCurrentService is the tuning.summon.get/status read.
type SummonTuningCurrentService interface {
	Current(context.Context) (appsummon.TuningResult, error)
}

// SummonTuningCurrent adapts the summon tuning document in force for the CLI
// and the GUI card.
func SummonTuningCurrent(service SummonTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) {
		return service.Current(ctx)
	}
}

// SummonTuningRevisionsService is the tuning.summon.revisions read.
type SummonTuningRevisionsService interface {
	Revisions(context.Context, int) (appsummon.TuningRevisionsResult, error)
}

// SummonTuningRevisions adapts the bounded summon history read for the CLI and
// the GUI restore list.
func SummonTuningRevisions(service SummonTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit := appsummon.DefaultTuningRevisionLimit
		if rawLimit := values.Get("limit"); rawLimit != "" {
			parsed, err := strconv.Atoi(rawLimit)
			if err != nil || parsed < 1 || parsed > appsummon.MaxTuningRevisionLimit {
				return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", appsummon.MaxTuningRevisionLimit), nil)
			}
			limit = parsed
		}
		return service.Revisions(ctx, limit)
	}
}
