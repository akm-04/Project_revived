package operatorapi

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"gxb.local/backend/v2/internal/application/operator"
	appshop "gxb.local/backend/v2/internal/application/shop"
)

// ShopTuningCurrentService is the tuning.shop.get/status read.
type ShopTuningCurrentService interface {
	Current(context.Context) (appshop.TuningResult, error)
}

// ShopTuningCurrent adapts the shop tuning document in force for the CLI and
// the GUI card.
func ShopTuningCurrent(service ShopTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) {
		return service.Current(ctx)
	}
}

// ShopTuningRevisionsService is the tuning.shop.revisions read.
type ShopTuningRevisionsService interface {
	Revisions(context.Context, int) (appshop.TuningRevisionsResult, error)
}

// ShopTuningRevisions adapts the bounded shop history read for the CLI and the
// GUI restore list.
func ShopTuningRevisions(service ShopTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit := appshop.DefaultTuningRevisionLimit
		if rawLimit := values.Get("limit"); rawLimit != "" {
			parsed, err := strconv.Atoi(rawLimit)
			if err != nil || parsed < 1 || parsed > appshop.MaxTuningRevisionLimit {
				return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", appshop.MaxTuningRevisionLimit), nil)
			}
			limit = parsed
		}
		return service.Revisions(ctx, limit)
	}
}
