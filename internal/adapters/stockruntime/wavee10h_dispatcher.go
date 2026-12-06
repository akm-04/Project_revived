package stockruntime

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// FireworkSendMID is MID 1328 FIREWORK_SEND (Firework.lua:36).
	FireworkSendMID uint16 = 1328
	// FireworkTakePhotoMID is MID 1329 FIREWORK_TAKE_PHOTO (Firework.lua:26).
	FireworkTakePhotoMID uint16 = 1329
	// YuanxiaoStartCookMID is MID 1552 YUANXIAO_START_COOK (Activity1089.lua:133).
	YuanxiaoStartCookMID uint16 = 1552
	// YuanxiaoFinishCookMID is MID 1553 YUANXIAO_FINISH_COOK (Activity1089.lua:184).
	YuanxiaoFinishCookMID uint16 = 1553
)

// The client's live firework announcement (Activities.lua:1477-1499
// activityBroadcast_) is a server push. I11A_EVENTS_EXTENSION_RUNTIME_V1 X0
// excludes push from this scope, so no broadcast path is invented here: the
// shared sky is served by the MID 229/234 details and the 1328/1329 replies.
//
// WaveE10HMIDs are the dedicated wire surfaces of activities 1075 and 1089.
var WaveE10HMIDs = []uint16{FireworkSendMID, FireworkTakePhotoMID, YuanxiaoStartCookMID, YuanxiaoFinishCookMID}

// WaveE10HFireworkPort is the application surface of activity 1075.
type WaveE10HFireworkPort interface {
	FireworkSend(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
	FireworkTakePhoto(context.Context, identity.ActorContext, int64, []float64, operation.Context) (map[string]any, error)
}

// WaveE10HYuanxiaoPort is the application surface of activity 1089.
type WaveE10HYuanxiaoPort interface {
	YuanxiaoStartCook(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	YuanxiaoFinishCook(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE10HFireworkDispatcher serves MIDs 1328 and 1329.
type WaveE10HFireworkDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE10HFireworkPort
}

func (d WaveE10HFireworkDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case FireworkSendMID:
		fireworkType, typeOK := topFloorInteger(params, "fire_type", true)
		amount, amountOK := topFloorInteger(params, "fire_num", true)
		if !typeOK || !amountOK || fireworkType <= 0 || amount <= 0 || !onlyStockGameplayParams(params, "fire_type", "fire_num") {
			return failureReply(malformed("wave_e10h_invalid_parameter"))
		}
		body, err := d.Service.FireworkSend(ctx, actor, fireworkType, amount, req.Envelope.Operation)
		if err != nil {
			return failWaveE10H(err)
		}
		if body == nil {
			body = map[string]any{}
		}
		return okI5(body)
	case FireworkTakePhotoMID:
		fireID, fireOK := topFloorInteger(params, "fire_id", true)
		times, timesErr := stockFloatList(params, "fire_times")
		if !fireOK || fireID <= 0 || timesErr != nil || len(times) == 0 || len(times) > 5 ||
			!onlyStockGameplayParams(params, "fire_id", "fire_times") {
			return failureReply(malformed("wave_e10h_invalid_parameter"))
		}
		body, err := d.Service.FireworkTakePhoto(ctx, actor, fireID, times, req.Envelope.Operation)
		if err != nil {
			return failWaveE10H(err)
		}
		if body == nil {
			body = map[string]any{}
		}
		return okI5(body)
	default:
		return failureReply(malformed("wave_e10h_invalid_parameter"))
	}
}

// WaveE10HYuanxiaoDispatcher serves MIDs 1552 and 1553.
type WaveE10HYuanxiaoDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE10HYuanxiaoPort
}

func (d WaveE10HYuanxiaoDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	params := req.Envelope.Params
	index, indexOK := topFloorInteger(params, "index", true)
	if !indexOK || index <= 0 || !onlyStockGameplayParams(params, "index") {
		return failureReply(malformed("wave_e10h_invalid_parameter"))
	}
	var (
		body map[string]any
		err  error
	)
	switch req.Envelope.MID {
	case YuanxiaoStartCookMID:
		body, err = d.Service.YuanxiaoStartCook(ctx, actor, index, req.Envelope.Operation)
	case YuanxiaoFinishCookMID:
		body, err = d.Service.YuanxiaoFinishCook(ctx, actor, index, req.Envelope.Operation)
	default:
		return failureReply(malformed("wave_e10h_invalid_parameter"))
	}
	if err != nil {
		return failWaveE10H(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

// stockFloatList parses the client's fire_times table: a JSON array of numbers.
func stockFloatList(params map[string]any, key string) ([]float64, error) {
	value, present := params[key]
	if !present || value == nil {
		return nil, errStockFloatList
	}
	switch entries := value.(type) {
	case []any:
		out := make([]float64, 0, len(entries))
		for _, entry := range entries {
			number, err := stockFloat(entry)
			if err != nil {
				return nil, err
			}
			out = append(out, number)
		}
		return out, nil
	case []float64:
		out := make([]float64, 0, len(entries))
		for _, entry := range entries {
			if math.IsNaN(entry) || math.IsInf(entry, 0) || entry < 0 {
				return nil, errStockFloatList
			}
			out = append(out, entry)
		}
		return out, nil
	default:
		return nil, errStockFloatList
	}
}

var errStockFloatList = errors.New("stock float list")

func stockFloat(value any) (float64, error) {
	var number float64
	switch typed := value.(type) {
	case json.Number:
		parsed, err := strconv.ParseFloat(typed.String(), 64)
		if err != nil {
			return 0, errStockFloatList
		}
		number = parsed
	case float64:
		number = typed
	case int64:
		number = float64(typed)
	case int:
		number = float64(typed)
	default:
		return 0, errStockFloatList
	}
	if math.IsNaN(number) || math.IsInf(number, 0) || number < 0 {
		return 0, errStockFloatList
	}
	return number, nil
}

var waveE10HFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e10h_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failWaveE10H(err error) httpedge.Response {
	return failureFromRows(waveE10HFailureRows, err)
}
