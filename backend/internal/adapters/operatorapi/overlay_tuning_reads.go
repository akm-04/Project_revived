package operatorapi

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"gxb.local/backend/v2/internal/application/i5/mailtuning"
	"gxb.local/backend/v2/internal/application/itemsenergy"
	"gxb.local/backend/v2/internal/application/memoir"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/socialexchange"
	"gxb.local/backend/v2/internal/application/socialinvite"
	"gxb.local/backend/v2/internal/application/topfloortuning"
)

// MemoirTuningCurrentService is the tuning.memoir.get/status read.
type MemoirTuningCurrentService interface {
	Current(context.Context) (memoir.TuningResult, error)
}

// MemoirTuningCurrent adapts the memoir tuning document in force.
func MemoirTuningCurrent(service MemoirTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) { return service.Current(ctx) }
}

// MemoirTuningRevisionsService is the tuning.memoir.revisions read.
type MemoirTuningRevisionsService interface {
	Revisions(context.Context, int) (memoir.TuningRevisionsResult, error)
}

// MemoirTuningRevisions adapts the bounded memoir history read.
func MemoirTuningRevisions(service MemoirTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit, err := tuningRevisionLimit(values, memoir.MaxTuningRevisionLimit, memoir.DefaultTuningRevisionLimit)
		if err != nil {
			return nil, err
		}
		return service.Revisions(ctx, limit)
	}
}

// ItemsEnergyTuningCurrentService is the tuning.itemsenergy.get/status read.
type ItemsEnergyTuningCurrentService interface {
	Current(context.Context) (itemsenergy.TuningResult, error)
}

// ItemsEnergyTuningCurrent adapts the items-energy tuning document in force.
func ItemsEnergyTuningCurrent(service ItemsEnergyTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) { return service.Current(ctx) }
}

// ItemsEnergyTuningRevisionsService is the tuning.itemsenergy.revisions read.
type ItemsEnergyTuningRevisionsService interface {
	Revisions(context.Context, int) (itemsenergy.TuningRevisionsResult, error)
}

// ItemsEnergyTuningRevisions adapts the bounded items-energy history read.
func ItemsEnergyTuningRevisions(service ItemsEnergyTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit, err := tuningRevisionLimit(values, itemsenergy.MaxTuningRevisionLimit, itemsenergy.DefaultTuningRevisionLimit)
		if err != nil {
			return nil, err
		}
		return service.Revisions(ctx, limit)
	}
}

// MailTuningCurrentService is the tuning.mail.get/status read.
type MailTuningCurrentService interface {
	Current(context.Context) (mailtuning.TuningResult, error)
}

// MailTuningCurrent adapts the mail tuning document in force.
func MailTuningCurrent(service MailTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) { return service.Current(ctx) }
}

// MailTuningRevisionsService is the tuning.mail.revisions read.
type MailTuningRevisionsService interface {
	Revisions(context.Context, int) (mailtuning.TuningRevisionsResult, error)
}

// MailTuningRevisions adapts the bounded mail history read.
func MailTuningRevisions(service MailTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit, err := tuningRevisionLimit(values, mailtuning.MaxTuningRevisionLimit, mailtuning.DefaultTuningRevisionLimit)
		if err != nil {
			return nil, err
		}
		return service.Revisions(ctx, limit)
	}
}

// SocialExchangeTuningCurrentService is the tuning.socialexchange.get/status read.
type SocialExchangeTuningCurrentService interface {
	Current(context.Context) (socialexchange.TuningResult, error)
}

// SocialExchangeTuningCurrent adapts the social-exchange tuning document in force.
func SocialExchangeTuningCurrent(service SocialExchangeTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) { return service.Current(ctx) }
}

// SocialExchangeTuningRevisionsService is the tuning.socialexchange.revisions read.
type SocialExchangeTuningRevisionsService interface {
	Revisions(context.Context, int) (socialexchange.TuningRevisionsResult, error)
}

// SocialExchangeTuningRevisions adapts the bounded social-exchange history read.
func SocialExchangeTuningRevisions(service SocialExchangeTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit, err := tuningRevisionLimit(values, socialexchange.MaxTuningRevisionLimit, socialexchange.DefaultTuningRevisionLimit)
		if err != nil {
			return nil, err
		}
		return service.Revisions(ctx, limit)
	}
}

// SocialInviteTuningCurrentService is the tuning.socialinvite.get/status read.
type SocialInviteTuningCurrentService interface {
	Current(context.Context) (socialinvite.TuningResult, error)
}

// SocialInviteTuningCurrent adapts the social-invite tuning document in force.
func SocialInviteTuningCurrent(service SocialInviteTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) { return service.Current(ctx) }
}

// SocialInviteTuningRevisionsService is the tuning.socialinvite.revisions read.
type SocialInviteTuningRevisionsService interface {
	Revisions(context.Context, int) (socialinvite.TuningRevisionsResult, error)
}

// SocialInviteTuningRevisions adapts the bounded social-invite history read.
func SocialInviteTuningRevisions(service SocialInviteTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit, err := tuningRevisionLimit(values, socialinvite.MaxTuningRevisionLimit, socialinvite.DefaultTuningRevisionLimit)
		if err != nil {
			return nil, err
		}
		return service.Revisions(ctx, limit)
	}
}

// TopFloorTuningCurrentService is the tuning.topfloor.get/status read.
type TopFloorTuningCurrentService interface {
	Current(context.Context) (topfloortuning.TuningResult, error)
}

// TopFloorTuningCurrent adapts the Top Floor task-ban document in force.
func TopFloorTuningCurrent(service TopFloorTuningCurrentService) Read {
	return func(ctx context.Context, _ url.Values) (any, error) { return service.Current(ctx) }
}

// TopFloorTuningRevisionsService is the tuning.topfloor.revisions read.
type TopFloorTuningRevisionsService interface {
	Revisions(context.Context, int) (topfloortuning.TuningRevisionsResult, error)
}

// TopFloorTuningRevisions adapts the bounded Top Floor history read.
func TopFloorTuningRevisions(service TopFloorTuningRevisionsService) Read {
	return func(ctx context.Context, values url.Values) (any, error) {
		limit, err := tuningRevisionLimit(values, topfloortuning.MaxTuningRevisionLimit, topfloortuning.DefaultTuningRevisionLimit)
		if err != nil {
			return nil, err
		}
		return service.Revisions(ctx, limit)
	}
}

// tuningRevisionLimit parses the shared ?limit= of every overlay history read.
func tuningRevisionLimit(values url.Values, maximum, standard int) (int, error) {
	limit := standard
	if rawLimit := values.Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > maximum {
			return 0, operator.Refuse(operator.CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", maximum), nil)
		}
		limit = parsed
	}
	return limit, nil
}
