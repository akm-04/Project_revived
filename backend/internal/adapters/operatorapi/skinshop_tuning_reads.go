package operatorapi

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"gxb.local/backend/v2/internal/application/operator"
	appskinshop "gxb.local/backend/v2/internal/application/skinshop"
)

// SkinShopTuningCurrentService is the tuning.skinshop.get/status read.
type SkinShopTuningCurrentService interface {
	Current(context.Context) (appskinshop.TuningResult, error)
}

// SkinShopTuningCurrent adapts the skin-shop overlay in force for the CLI and
// the GUI card.
func SkinShopTuningCurrent(service SkinShopTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) {
		return service.Current(ctx)
	}
}

// SkinShopTuningRevisionsService is the tuning.skinshop.revisions read.
type SkinShopTuningRevisionsService interface {
	Revisions(context.Context, int) (appskinshop.TuningRevisionsResult, error)
}

// SkinShopTuningRevisions adapts the bounded skin-shop history read for the CLI
// and the GUI restore list.
func SkinShopTuningRevisions(service SkinShopTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit := appskinshop.DefaultTuningRevisionLimit
		if rawLimit := values.Get("limit"); rawLimit != "" {
			parsed, err := strconv.Atoi(rawLimit)
			if err != nil || parsed < 1 || parsed > appskinshop.MaxTuningRevisionLimit {
				return nil, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", appskinshop.MaxTuningRevisionLimit), nil)
			}
			limit = parsed
		}
		return service.Revisions(ctx, limit)
	}
}

// SkinShopTuningCatalogService is the tuning.skinshop.catalog read.
type SkinShopTuningCatalogService interface {
	Catalog(context.Context) (appskinshop.TuningCatalogResult, error)
}

// SkinShopTuningCatalog adapts the resolved catalogue for the GUI table.
func SkinShopTuningCatalog(service SkinShopTuningCatalogService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) {
		return service.Catalog(ctx)
	}
}
