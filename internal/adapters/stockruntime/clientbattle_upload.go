package stockruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"

	appcombat "gxb.local/backend/v2/internal/application/combat"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// Client-battle refusal symbols of CLIENT_BATTLE_ROUTE_V3 ruling 14. The OTA
// hook reads the symbol, while the body keeps the project's D5 35028 envelope
// (R4_PART4_DESIGN) so an old or stock caller still has a message.lua row.
const (
	clientBattleForbidden = "CLIENT_BATTLE_FORBIDDEN"
	clientBattleConflict  = "CLIENT_BATTLE_CONFLICT"
	clientBattleExpired   = "CLIENT_BATTLE_EXPIRED"
	clientBattleInvalid   = "CLIENT_BATTLE_INVALID"
)

const maxClientBattleCounter = 1<<31 - 1

// ClientBattleUploadPort is the combat owner's winner fence the wire calls,
// plus ruling 7's prompt decline of an upload the wire refused before the
// fence.
type ClientBattleUploadPort interface {
	UploadClientResult(context.Context, identity.ActorContext, ids.UUID, appcombat.ClientUpload) (appcombat.ClientUploadState, error)
	DeclineRefusedUpload(context.Context, identity.ActorContext, ids.UUID) error
}

// ClientBattleUploadDispatcher serves MID 9901 (ruling 14). It authenticates
// the stock bearer and the current gameplay context exactly as the stock
// dispatchers do, decodes the tagged union from the exact payload bytes, and
// hands the service its already-decoded upload.
type ClientBattleUploadDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   ClientBattleUploadPort
}

func (d ClientBattleUploadDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, failure := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if failure != nil {
		if failure.Cause != nil {
			logClientBattleUploadRefusal("authorization", failure.Cause)
		}
		return *failure
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	upload, err := decodeClientUpload(req.RawPayload)
	if err != nil {
		logClientBattleUploadRefusal("decode", err)
		d.declineRefusedUpload(ctx, actor, req.RawPayload)
		response := failureReply(malformed(clientBattleInvalid))
		response.Cause = err
		return response
	}
	state, err := d.Service.UploadClientResult(ctx, actor, actor.ContextID.UUID(), upload)
	if err != nil {
		return failClientBattleUpload(err)
	}
	if state != appcombat.ClientUploadStored && state != appcombat.ClientUploadIdempotent {
		return failureReply(defect(errors.New("client battle upload returned no acknowledgement state")))
	}
	return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"state": string(state)}}
}

func failClientBattleUpload(err error) httpedge.Response {
	switch {
	case errors.Is(err, appcombat.ErrClientBattleForbidden):
		logClientBattleUploadRefusal("service", err)
		return clientBattleRefusal(http.StatusForbidden, clientBattleForbidden, err)
	case errors.Is(err, appcombat.ErrClientBattleConflict):
		logClientBattleUploadRefusal("service", err)
		return clientBattleRefusal(http.StatusConflict, clientBattleConflict, err)
	case errors.Is(err, appcombat.ErrClientBattleExpired):
		logClientBattleUploadRefusal("service", err)
		return clientBattleRefusal(http.StatusConflict, clientBattleExpired, err)
	case errors.Is(err, appcombat.ErrClientBattleInvalid):
		logClientBattleUploadRefusal("service", err)
		response := failureReply(malformed(clientBattleInvalid))
		response.Cause = err
		return response
	default:
		return failureFromRows(nil, err)
	}
}

func logClientBattleUploadRefusal(stage string, cause error) {
	log.Printf("combat client battle event=refusal stage=%s cause=%q", stage, cause)
}

// declineRefusedUpload applies CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1
// ruling 7: the authenticated actor's ISSUED job is declined at once instead of
// waiting for its deadline. The application re-checks the actor; a payload
// whose attempt id does not parse changes nothing.
func (d ClientBattleUploadDispatcher) declineRefusedUpload(ctx context.Context, actor identity.ActorContext, raw []byte) {
	if d.Service == nil {
		return
	}
	attemptID, ok := refusedUploadAttemptID(raw)
	if !ok {
		return
	}
	if err := d.Service.DeclineRefusedUpload(ctx, actor, attemptID); err != nil {
		log.Printf("combat client battle event=refusal stage=refused_decline cause=%q", err)
	}
}

// refusedUploadAttemptID reads only the attempt id of a payload the strict
// decoder refused; a canonical UUID is required.
func refusedUploadAttemptID(raw []byte) (ids.UUID, bool) {
	var envelope struct {
		AttemptID *string `json:"attempt_id"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.AttemptID == nil {
		return ids.UUID{}, false
	}
	attemptID, err := ids.ParseUUID(*envelope.AttemptID)
	if err != nil || attemptID.String() != *envelope.AttemptID {
		return ids.UUID{}, false
	}
	return attemptID, true
}

// clientBattleUploadEnvelope accepts only ruling 14's fields plus the stock
// request wrapper. DisallowUnknownFields makes an unknown member a decode
// error; the raw member types let the tagged-union rules stay explicit.
type clientBattleUploadEnvelope struct {
	MID        json.RawMessage `json:"mid"`
	Token      json.RawMessage `json:"token"`
	Region     json.RawMessage `json:"region"`
	Version    json.RawMessage `json:"v_"`
	AppVersion json.RawMessage `json:"app_v"`
	Platform   json.RawMessage `json:"platform"`

	AttemptID     *string              `json:"attempt_id"`
	EngineABI     *string              `json:"engine_abi"`
	CorpusID      *string              `json:"corpus_id"`
	EngineMS      json.RawMessage      `json:"engine_ms"`
	WallMS        json.RawMessage      `json:"wall_ms"`
	SetupMS       json.RawMessage      `json:"setup_ms"`
	Result        *string              `json:"result"`
	Outcome       *clientBattleOutcome `json:"outcome"`
	Report        json.RawMessage      `json:"report"`
	Draws         json.RawMessage      `json:"draws"`
	Reseeds       json.RawMessage      `json:"reseeds"`
	DeclineReason *string              `json:"decline_reason"`
}

type clientBattleOutcome struct {
	Star        json.RawMessage `json:"star"`
	TimedOut    *bool           `json:"timed_out"`
	Frames      json.RawMessage `json:"frames"`
	ReportError *bool           `json:"report_error"`
}

var errClientBattleUploadDecode = errors.New("client battle upload: invalid wire")

func clientBattleDecodeFailure(reason string) error {
	return fmt.Errorf("%w: %s", errClientBattleUploadDecode, reason)
}

// decodeClientUpload is MID 9901's strict tagged-union decoder. It rejects
// duplicate keys, unknown fields, non-integer or out-of-range numbers, a
// numeric attempt id and a report that is not a JSON object, either directly or
// as the JSON text inside a string. The report's own
// REPLAY_REPORT_SCHEMA_V1 validation stays in the service, under the attempt
// lock, because an invalid report records a durable fallback.
func decodeClientUpload(raw []byte) (appcombat.ClientUpload, error) {
	if len(raw) == 0 || len(raw) > 1<<20 {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("payload size is outside 1..1048576 bytes")
	}
	if err := validateClientBattlePayload(raw); err != nil {
		return appcombat.ClientUpload{}, fmt.Errorf("%w: %v", errClientBattleUploadDecode, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	var envelope clientBattleUploadEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return appcombat.ClientUpload{}, fmt.Errorf("%w: envelope contains an unknown field or invalid field type: %v", errClientBattleUploadDecode, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("trailing JSON after the upload envelope")
	}
	upload, err := decodeClientBattleUnion(envelope)
	if err != nil {
		return appcombat.ClientUpload{}, err
	}
	if err = upload.Validate(); err != nil {
		return appcombat.ClientUpload{}, err
	}
	return upload, nil
}

func decodeClientBattleUnion(envelope clientBattleUploadEnvelope) (appcombat.ClientUpload, error) {
	if envelope.AttemptID == nil {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("attempt_id is missing or not a string")
	}
	if envelope.EngineABI == nil {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("engine_abi is missing or not a string")
	}
	if envelope.CorpusID == nil {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("corpus_id is missing or not a string")
	}
	if envelope.Result == nil {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("result is missing or not a string")
	}
	attemptID, err := ids.ParseUUID(*envelope.AttemptID)
	if err != nil || attemptID.String() != *envelope.AttemptID {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("attempt_id is not a canonical UUID string")
	}
	if !d.ValidEngineABI(*envelope.EngineABI) || !d.ValidCorpusID(*envelope.CorpusID) {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("engine_abi or corpus_id does not match its registered grammar")
	}
	engineMS, ok := exactInteger(envelope.EngineMS, 0, d.MaxClientJobEngineMS)
	if !ok {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("engine_ms must be an exact JSON integer in 0..600000")
	}
	// V6 timing telemetry: optional, validated when present, never stored in
	// the decision (the engine ABI and report are the resolution identity).
	if len(envelope.WallMS) != 0 {
		if _, ok := exactInteger(envelope.WallMS, 0, d.MaxClientJobEngineMS); !ok {
			return appcombat.ClientUpload{}, clientBattleDecodeFailure("wall_ms must be an exact JSON integer in 0..600000")
		}
	}
	if len(envelope.SetupMS) != 0 {
		if _, ok := exactInteger(envelope.SetupMS, 0, d.MaxClientJobEngineMS); !ok {
			return appcombat.ClientUpload{}, clientBattleDecodeFailure("setup_ms must be an exact JSON integer in 0..600000")
		}
	}
	upload := appcombat.ClientUpload{AttemptID: attemptID, EngineABI: *envelope.EngineABI, CorpusID: *envelope.CorpusID, EngineMS: engineMS}
	switch appcombat.ClientUploadResult(*envelope.Result) {
	case appcombat.ClientUploadUploaded:
		return decodeClientBattleUploaded(upload, envelope)
	case appcombat.ClientUploadDeclined:
		return decodeClientBattleDeclined(upload, envelope)
	default:
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("result must be UPLOADED or DECLINED")
	}
}

func decodeClientBattleUploaded(upload appcombat.ClientUpload, envelope clientBattleUploadEnvelope) (appcombat.ClientUpload, error) {
	if envelope.DeclineReason != nil || envelope.Outcome == nil || len(envelope.Report) == 0 {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("UPLOADED requires outcome and report and forbids decline_reason")
	}
	outcome, err := decodeClientBattleOutcome(envelope.Outcome)
	if err != nil {
		return appcombat.ClientUpload{}, err
	}
	draws, ok := exactInteger(envelope.Draws, 0, maxClientBattleCounter)
	if !ok {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("draws must be an exact JSON integer in 0..2147483647")
	}
	reseeds, ok := exactInteger(envelope.Reseeds, 0, maxClientBattleCounter)
	if !ok {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("reseeds must be an exact JSON integer in 0..2147483647")
	}
	report, err := clientBattleReportBytes(envelope.Report)
	if err != nil {
		return appcombat.ClientUpload{}, err
	}
	upload.Result = appcombat.ClientUploadUploaded
	upload.Outcome = outcome
	upload.Report = report
	upload.Draws = uint64(draws)
	upload.Reseeds = uint64(reseeds)
	return upload, nil
}

func decodeClientBattleDeclined(upload appcombat.ClientUpload, envelope clientBattleUploadEnvelope) (appcombat.ClientUpload, error) {
	if envelope.DeclineReason == nil || envelope.Outcome != nil || len(envelope.Report) != 0 ||
		len(envelope.Draws) != 0 || len(envelope.Reseeds) != 0 {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("DECLINED requires decline_reason and forbids outcome, report, draws, and reseeds")
	}
	reason := d.DeclineReason(*envelope.DeclineReason)
	if !reason.Valid() {
		return appcombat.ClientUpload{}, clientBattleDecodeFailure("decline_reason is not a registered value")
	}
	upload.Result = appcombat.ClientUploadDeclined
	upload.DeclineReason = reason
	return upload, nil
}

func decodeClientBattleOutcome(outcome *clientBattleOutcome) (d.Outcome, error) {
	star, ok := exactInteger(outcome.Star, 0, 3)
	if !ok {
		return d.Outcome{}, clientBattleDecodeFailure("outcome.star must be an exact JSON integer in 0..3")
	}
	frames, ok := exactInteger(outcome.Frames, 0, maxClientBattleCounter)
	if !ok {
		return d.Outcome{}, clientBattleDecodeFailure("outcome.frames must be an exact JSON integer in 0..2147483647")
	}
	if outcome.TimedOut == nil {
		return d.Outcome{}, clientBattleDecodeFailure("outcome.timed_out is missing or not a boolean")
	}
	if outcome.ReportError == nil {
		return d.Outcome{}, clientBattleDecodeFailure("outcome.report_error is missing or not a boolean")
	}
	return d.Outcome{Star: star, TimedOut: *outcome.TimedOut, Frames: frames, ReportError: *outcome.ReportError}, nil
}

// exactInteger accepts only a JSON number token whose text is an exact int64
// in range. A float, an exponent form, a quoted number and null all fail.
func exactInteger(raw json.RawMessage, minimum, maximum int64) (int64, bool) {
	text := string(bytes.TrimSpace(raw))
	if text == "" || text[0] == '"' || text == "null" {
		return 0, false
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value < minimum || value > maximum {
		return 0, false
	}
	return value, true
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}'
}

// clientBattleReportBytes returns the report object bytes from either the
// object form or the JSON-string form the shipped OTA overlay sends. Only the
// string form needs the inner walk: the outer walk sees one string token.
func clientBattleReportBytes(raw json.RawMessage) ([]byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, clientBattleDecodeFailure("report is missing")
	}
	if isJSONObject(trimmed) {
		return append([]byte(nil), trimmed...), nil
	}
	if trimmed[0] != '"' {
		return nil, clientBattleDecodeFailure("report must be an object or a JSON string containing an object")
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err != nil {
		return nil, clientBattleDecodeFailure("report JSON string cannot be decoded")
	}
	inner := []byte(text)
	if len(inner) == 0 || len(inner) > 1<<20 || !isJSONObject(inner) {
		return nil, clientBattleDecodeFailure("report string must contain an object within 1048576 bytes")
	}
	if err := validateClientBattlePayload(inner); err != nil {
		return nil, fmt.Errorf("%w: report JSON validation failed: %v", errClientBattleUploadDecode, err)
	}
	return inner, nil
}

// validateClientBattlePayload refuses duplicate member names at every depth
// and bounds the walk like the edge's structured budgets. encoding/json keeps
// the last duplicate silently, which a tagged union must never accept.
func validateClientBattlePayload(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	nodes := 0
	var walk func(int) (bool, error)
	walk = func(depth int) (bool, error) {
		nodes++
		if depth > 64 || nodes > 100000 {
			return false, errors.New("JSON depth or node budget exceeded")
		}
		token, err := decoder.Token()
		if err != nil {
			return false, err
		}
		delimiter, ok := token.(json.Delim)
		if !ok {
			return false, nil
		}
		switch delimiter {
		case '{':
			seen := map[string]bool{}
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return false, err
				}
				key, ok := keyToken.(string)
				if !ok {
					return false, errors.New("JSON object member name is not a string")
				}
				if seen[key] {
					return true, nil
				}
				seen[key] = true
				if duplicate, err := walk(depth + 1); duplicate || err != nil {
					return duplicate, err
				}
			}
			end, err := decoder.Token()
			if err != nil || end != json.Delim('}') {
				return false, errors.New("JSON object is not closed")
			}
		case '[':
			for decoder.More() {
				if duplicate, err := walk(depth + 1); duplicate || err != nil {
					return duplicate, err
				}
			}
			end, err := decoder.Token()
			if err != nil || end != json.Delim(']') {
				return false, errors.New("JSON array is not closed")
			}
		default:
			return false, errors.New("JSON contains an unexpected delimiter")
		}
		return false, nil
	}
	duplicate, err := walk(1)
	if err != nil {
		return err
	}
	if duplicate {
		return errors.New("duplicate JSON member name")
	}
	if _, err = decoder.Token(); err != io.EOF {
		return errors.New("trailing JSON data")
	}
	return nil
}
