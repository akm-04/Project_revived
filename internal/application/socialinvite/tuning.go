package socialinvite

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"

	"gxb.local/backend/v2/internal/foundation/tx"
)

// Settings is the D476 validated override/off hook. There is no operator
// endpoint before I11; an absent or invalid payload keeps source policy.
type Settings interface {
	TuningTx(context.Context, tx.Queryer) (json.RawMessage, error)
}

// TuningDocument is the stored social-invite overlay document, the same shape
// the gameplay decodes.
type TuningDocument = inviteTuning

// FactoryRevision is the settings revision of the factory source-policy
// document (invitation off false), which leaves the source policy in force.
const FactoryRevision = "factory"

type inviteTuning struct {
	Version       int    `json:"version"`
	Revision      string `json:"revision"`
	InvitationOff bool   `json:"invitation_off"`
}

// decodeInviteTuning is the one strict decode the gameplay hook and the operator
// writer share, so a document the writer accepts can never be one the gameplay
// ignores.
func decodeInviteTuning(raw json.RawMessage) (inviteTuning, bool) {
	if len(raw) == 0 {
		return inviteTuning{}, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var settings inviteTuning
	if decoder.Decode(&settings) != nil {
		return inviteTuning{}, false
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return inviteTuning{}, false
	}
	if settings.Version != 1 || strings.TrimSpace(settings.Revision) == "" || len(settings.Revision) > 128 {
		return inviteTuning{}, false
	}
	return settings, true
}

func invitationOff(raw json.RawMessage) bool {
	settings, ok := decodeInviteTuning(raw)
	return ok && settings.InvitationOff
}

// decodeTuningStrict decodes the writer's small control payloads with the same
// unknown-field and trailing-data rules as the overlay document.
func decodeTuningStrict(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrProof
	}
	return nil
}
