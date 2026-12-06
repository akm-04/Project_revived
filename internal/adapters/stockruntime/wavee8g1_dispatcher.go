package stockruntime

import (
	"context"
	"fmt"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee8g1"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// AddNewYearWishMID is MID 1397 ADD_NEWYEAR_WISH.
	AddNewYearWishMID uint16 = 1397
	// GetBulletScreenMID is MID 1398 GET_BULLET_SCREEN.
	GetBulletScreenMID uint16 = 1398
	// TextPaperQuizStartMID is MID 2566 TEXT_PAPER_QUIZ_START.
	TextPaperQuizStartMID uint16 = 2566
	// TextPaperQuizAnswerMID is MID 2567 TEXT_PAPER_QUIZ_ANSWER.
	TextPaperQuizAnswerMID uint16 = 2567
	// CvLinkAnswerMID is MID 2657 CV_LINK_ANSWER.
	CvLinkAnswerMID uint16 = 2657
)

// WaveE8G1MIDs are the dedicated wire surfaces of activities 1085, 1147 and
// 1170.
var WaveE8G1MIDs = []uint16{AddNewYearWishMID, GetBulletScreenMID, TextPaperQuizStartMID, TextPaperQuizAnswerMID, CvLinkAnswerMID}

// WaveE8G1Port is the application surface of the three activities.
type WaveE8G1Port interface {
	SubmitWish(context.Context, identity.ActorContext, string, operation.Context) (map[string]any, error)
	BulletScreen(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	StartQuiz(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	AnswerQuiz(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	AnswerCvLink(context.Context, identity.ActorContext, app.CvLinkAnswer, operation.Context) (map[string]any, error)
}

// WaveE8G1Dispatcher serves MIDs 1397, 1398, 2566, 2567 and 2657.
type WaveE8G1Dispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE8G1Port
}

func (d WaveE8G1Dispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	params := req.Envelope.Params
	bad := failureReply(malformed("wave_e8g1_invalid_parameter"))
	var body map[string]any
	var err error
	switch req.Envelope.MID {
	case AddNewYearWishMID:
		message, ok := params["msg"].(string)
		if !ok || !onlyStockGameplayParams(params, "msg") {
			return bad
		}
		body, err = d.Service.SubmitWish(c, actor, message, req.Envelope.Operation)
	case GetBulletScreenMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err = d.Service.BulletScreen(c, actor, req.Envelope.Operation)
	case TextPaperQuizStartMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err = d.Service.StartQuiz(c, actor, req.Envelope.Operation)
	case TextPaperQuizAnswerMID:
		answerID, ok := topFloorInteger(params, "answer_id", true)
		if !ok || !onlyStockGameplayParams(params, "answer_id") {
			return bad
		}
		body, err = d.Service.AnswerQuiz(c, actor, answerID, req.Envelope.Operation)
	case CvLinkAnswerMID:
		ids, idsPresent, idsErr := optionalInt64List(params, "ids")
		names, namesPresent, namesErr := stringList(params, "names")
		if idsErr != nil || namesErr != nil || !idsPresent || !namesPresent ||
			!onlyStockGameplayParams(params, "ids", "names") {
			return bad
		}
		body, err = d.Service.AnswerCvLink(c, actor, app.CvLinkAnswer{IDs: ids, Names: names}, req.Envelope.Operation)
	default:
		return bad
	}
	if err != nil {
		return failWaveE8G1(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

// stringList parses a required JSON string array.
func stringList(params map[string]any, key string) ([]string, bool, error) {
	raw, present := params[key]
	if !present {
		return nil, false, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, false, fmt.Errorf("invalid %s", key)
	}
	out := make([]string, 0, len(list))
	for _, element := range list {
		text, ok := element.(string)
		if !ok {
			return nil, false, fmt.Errorf("invalid %s", key)
		}
		out = append(out, text)
	}
	return out, true, nil
}

var waveE8G1FailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e8g1_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failWaveE8G1(err error) httpedge.Response {
	return failureFromRows(waveE8G1FailureRows, err)
}
