package operatorapi

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	appcommerce "gxb.local/backend/v2/internal/application/commerceprivilege"
	"gxb.local/backend/v2/internal/application/operator"
)

// RechargeTuningCurrentService is the tuning.recharge.get/status read.
type RechargeTuningCurrentService interface {
	Current(context.Context) (appcommerce.RechargeTuningResult, error)
}

// RechargeTuningCurrent adapts the recharge tuning document in force for the
// CLI and the GUI card.
func RechargeTuningCurrent(service RechargeTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) {
		return service.Current(ctx)
	}
}

// RechargeTuningRevisionsService is the tuning.recharge.revisions read.
type RechargeTuningRevisionsService interface {
	Revisions(context.Context, int) (appcommerce.RechargeTuningRevisionsResult, error)
}

// RechargeTuningRevisions adapts the bounded recharge history read for the CLI
// and the GUI restore list.
func RechargeTuningRevisions(service RechargeTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit := appcommerce.DefaultRechargeRevisionLimit
		if rawLimit := values.Get("limit"); rawLimit != "" {
			parsed, err := strconv.Atoi(rawLimit)
			if err != nil || parsed < 1 || parsed > appcommerce.MaxRechargeRevisionLimit {
				return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", appcommerce.MaxRechargeRevisionLimit), nil)
			}
			limit = parsed
		}
		return service.Revisions(ctx, limit)
	}
}
