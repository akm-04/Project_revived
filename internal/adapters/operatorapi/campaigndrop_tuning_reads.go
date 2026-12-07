package operatorapi

import (
	"context"
	"net/url"

	"gxb.local/backend/v2/internal/application/campaigndrop"
)

// CampaignDropTuningCurrentService is the tuning.campaigndrop.get/status read.
type CampaignDropTuningCurrentService interface {
	Current(context.Context) (campaigndrop.TuningResult, error)
}

// CampaignDropTuningCurrent adapts the campaign drop document in force.
func CampaignDropTuningCurrent(service CampaignDropTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) { return service.Current(ctx) }
}

// CampaignDropTuningRevisionsService is the tuning.campaigndrop.revisions read.
type CampaignDropTuningRevisionsService interface {
	Revisions(context.Context, int) (campaigndrop.TuningRevisionsResult, error)
}

// CampaignDropTuningRevisions adapts the bounded campaign drop history read.
func CampaignDropTuningRevisions(service CampaignDropTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit, err := tuningRevisionLimit(values, campaigndrop.MaxTuningRevisionLimit, campaigndrop.DefaultTuningRevisionLimit)
		if err != nil {
			return nil, err
		}
		return service.Revisions(ctx, limit)
	}
}
