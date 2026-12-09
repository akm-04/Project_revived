package characterhero

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	lib "gxb.local/backend/v2/internal/domain/librarylocal"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	// OperatorHeroStatsPolicyVersion is the owner policy version of an
	// operator player.hero.set edit.
	OperatorHeroStatsPolicyVersion = "I11A_OPERATOR_HERO_STATS_V1"
	operatorHeroStatsClass         = "I11A_OPERATOR_HERO_STATS"
	operatorHeroStatsSchema        = "gxb.character_hero.operator_stats.v1"
	operatorHeroStatsDomain        = "character-hero"
	operatorHeroStatsOperation     = "operator-hero-set-stats"
)

// OperatorHeroStats is one operator player.hero.set edit. A nil field is left
// unchanged; a changed level starts at the cumulative EXP floor of that level.
type OperatorHeroStats struct {
	Level *int64
	Star  *int64
	Color *int64
}

// OperatorHeroRow is one player.heroes row: the picker identity is partner_id,
// the same identity the stock roster and every Hero command use.
type OperatorHeroRow struct {
	PartnerID    int64 `json:"partner_id"`
	TableID      int64 `json:"table_id"`
	Level        int64 `json:"level"`
	Star         int64 `json:"star"`
	Color        int64 `json:"color"`
	Exp          int64 `json:"exp"`
	StateVersion int64 `json:"state_version"`
}

// OperatorHeroStatsResult is the command reply and the stored receipt payload.
type OperatorHeroStatsResult struct {
	PartnerID    int64 `json:"partner_id"`
	OldLevel     int64 `json:"old_level"`
	OldStar      int64 `json:"old_star"`
	OldColor     int64 `json:"old_color"`
	Level        int64 `json:"level"`
	Star         int64 `json:"star"`
	Color        int64 `json:"color"`
	Exp          int64 `json:"exp"`
	StateVersion int64 `json:"state_version"`
}

// OperatorHeroRangeError is a permanent refusal of a field outside the
// player-qualified cap the owner enforces (level against hero_lev, color
// against the player's max-color policy).
type OperatorHeroRangeError struct {
	Field     string
	Requested int64
	Min       int64
	Max       int64
}

func (e *OperatorHeroRangeError) Error() string {
	return fmt.Sprintf("character hero: %s %d is outside %d..%d", e.Field, e.Requested, e.Min, e.Max)
}

func (edit OperatorHeroStats) anyField() bool {
	return edit.Level != nil || edit.Star != nil || edit.Color != nil
}

// OperatorHeroesTx lists the player's Heroes for the operator picker.
func (s Service) OperatorHeroesTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID) ([]OperatorHeroRow, error) {
	if q == nil || !playerID.Valid() || s.ProgressionStore == nil {
		return nil, errors.New("character hero: invalid operator Hero read")
	}
	heroes, err := s.ProgressionStore.ListHeroesTx(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	out := make([]OperatorHeroRow, 0, len(heroes))
	for _, hero := range heroes {
		out = append(out, OperatorHeroRow{PartnerID: hero.PartnerID, TableID: hero.TableID, Level: hero.Level, Star: hero.Star, Color: hero.Color, Exp: hero.Exp, StateVersion: hero.StateVersion})
	}
	return out, nil
}

// SetOperatorHeroStatsTx applies player.hero.set in the caller's (operator bus)
// transaction through the Hero owner: the same progression, Girls Log and
// objective-fact effects the stock level, evolution and promotion commands
// produce. The receipt makes the owner write replay-safe by command key.
func (s Service) SetOperatorHeroStatsTx(ctx context.Context, transaction tx.Tx, admin appi5.AdminOperator, playerID identity.PlayerID, partnerID int64, edit OperatorHeroStats, key string, op operation.Context) (OperatorHeroStatsResult, error) {
	var zero OperatorHeroStatsResult
	if admin.Validate() != nil {
		return zero, errors.New("character hero: operator identity and reason are required")
	}
	if transaction == nil || !playerID.Valid() || partnerID <= 0 || key == "" || op.StartedAt.IsZero() || !edit.anyField() {
		return zero, errors.New("character hero: invalid operator Hero stat edit")
	}
	if s.ProgressionStore == nil || s.Progression == nil || s.PlayerLevel == nil || s.MaxHeroColorPolicy == nil || s.Receipts == nil || s.ReceiptRead == nil {
		return zero, errors.New("character hero: incomplete operator Hero stat service")
	}
	bound, revision, err := s.bindProgressionContent(ctx, op)
	if err != nil {
		return zero, err
	}
	if edit.Color != nil {
		bound, err = bindPolicyRef(bound, heroPromotionMaxColorPolicyRef, s.MaxHeroColorPolicy.MaxHeroColorPolicyRevision())
		if err != nil {
			return zero, err
		}
	}
	ownerKey := admin.ID + ":" + key
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(playerID), 10), Domain: operatorHeroStatsDomain, Operation: operatorHeroStatsOperation, SemanticKey: ownerKey}
	fingerprint, err := receipt.FingerprintRequest(map[string]any{"player_id": int64(playerID), "partner_id": partnerID, "level": edit.Level, "star": edit.Star, "color": edit.Color})
	if err != nil {
		return zero, err
	}
	prior, found, err := s.Receipts.FindTx(ctx, transaction, id)
	if err != nil {
		return zero, err
	}
	if found {
		if prior.RequestFingerprint != fingerprint {
			return zero, &receipt.ConflictError{Identity: id}
		}
		var stored OperatorHeroStatsResult
		if err := json.Unmarshal(prior.ResultPayload, &stored); err != nil {
			return zero, err
		}
		return stored, nil
	}
	heroes, err := s.ProgressionStore.ListHeroesTx(ctx, transaction, playerID)
	if err != nil {
		return zero, err
	}
	owned := false
	for _, candidate := range heroes {
		if candidate.PartnerID == partnerID {
			owned = true
			break
		}
	}
	if !owned {
		return zero, ErrHeroNotFound
	}
	hero, err := s.ProgressionStore.LockHeroByPartnerIDTx(ctx, transaction, playerID, partnerID)
	if err != nil {
		return zero, err
	}
	old := hero
	at := op.StartedAt.UTC()
	if edit.Level != nil {
		playerLevel, levelErr := s.PlayerLevel.PlayerLevelTx(ctx, transaction, playerID)
		if levelErr != nil {
			return zero, levelErr
		}
		maxLevel, levelErr := s.Progression.HeroMaxLevelTx(ctx, transaction, revision, playerLevel)
		if levelErr != nil {
			return zero, levelErr
		}
		if *edit.Level < 1 || *edit.Level > maxLevel {
			return zero, &OperatorHeroRangeError{Field: "level", Requested: *edit.Level, Min: 1, Max: maxLevel}
		}
		if *edit.Level != hero.Level {
			thresholds, levelErr := s.Progression.HeroExpPolicyTx(ctx, transaction, revision, maxLevel)
			if levelErr != nil {
				return zero, levelErr
			}
			hero.Exp = int64(0)
			if *edit.Level > 1 {
				hero.Exp = thresholds[*edit.Level-2].TotalExp
			}
			hero.Level = *edit.Level
		}
	}
	if edit.Star != nil {
		if *edit.Star < 1 || *edit.Star > character.MaxHeroStar {
			return zero, &OperatorHeroRangeError{Field: "star", Requested: *edit.Star, Min: 1, Max: character.MaxHeroStar}
		}
		hero.Star = *edit.Star
	}
	if edit.Color != nil {
		maxColor, colorErr := s.MaxHeroColorPolicy.MaxHeroColorTx(ctx, transaction, playerID, bound)
		if colorErr != nil {
			return zero, colorErr
		}
		if maxColor < 1 || maxColor > 16 {
			return zero, errors.New("character hero: invalid max_color policy value")
		}
		if *edit.Color < 1 || *edit.Color > maxColor {
			return zero, &OperatorHeroRangeError{Field: "color", Requested: *edit.Color, Min: 1, Max: maxColor}
		}
		hero.Color = *edit.Color
	}
	changed := hero.Level != old.Level || hero.Star != old.Star || hero.Color != old.Color
	if changed {
		oldVersion := old.StateVersion
		next := hero
		next.StateVersion = oldVersion + 1
		next.UpdatedAt = at
		if err := s.ProgressionStore.SaveHeroStateTx(ctx, transaction, next, oldVersion); err != nil {
			return zero, err
		}
		hero = next
	}
	if hero.Star > old.Star {
		for target := old.Star + 1; target <= hero.Star; target++ {
			logID, ok := lib.StarLogID(target)
			if !ok {
				continue
			}
			if err := s.recordHeroJournalTx(ctx, transaction, playerID, partnerID, logID, at); err != nil {
				return zero, err
			}
		}
	}
	if hero.Color > old.Color {
		for target := old.Color + 1; target <= hero.Color; target++ {
			logID, ok := lib.ColorLogID(target)
			if !ok {
				continue
			}
			if err := s.recordHeroJournalTx(ctx, transaction, playerID, partnerID, logID, at); err != nil {
				return zero, err
			}
		}
		if s.objectiveFactsReady() {
			timed, bindErr := s.Timed.Binder.Bind(ctx, bound)
			if bindErr != nil {
				return zero, bindErr
			}
			factContext, prepareErr := s.Facts.PrepareTx(ctx, transaction, playerID, timed)
			if prepareErr != nil {
				return zero, prepareErr
			}
			facts := []objective.Fact{{PlayerID: playerID, SourceDomain: operatorHeroStatsDomain, SourceBusinessKey: bound.ID.String(), Kind: "HERO_PROMOTED", Delta: hero.Color - old.Color}}
			if old.Color < objective.HeroOrangeColor && hero.Color >= objective.HeroOrangeColor {
				facts = append(facts, objective.Fact{PlayerID: playerID, SourceDomain: operatorHeroStatsDomain, SourceBusinessKey: bound.ID.String(), Kind: objective.ScopedKind(objective.PromotedPartnerKind, hero.OriginTableID), Delta: 1})
			}
			if err := s.Facts.RecordTx(factContext, transaction, bound, facts...); err != nil {
				return zero, err
			}
		}
	}
	result := OperatorHeroStatsResult{PartnerID: hero.PartnerID, OldLevel: old.Level, OldStar: old.Star, OldColor: old.Color, Level: hero.Level, Star: hero.Star, Color: hero.Color, Exp: hero.Exp, StateVersion: hero.StateVersion}
	payload, err := json.Marshal(result)
	if err != nil {
		return zero, err
	}
	entry, err := receipt.New(bound, id, operatorHeroStatsClass, operatorHeroStatsSchema, payload, fingerprint)
	if err != nil {
		return zero, err
	}
	entry.PolicyVersion = OperatorHeroStatsPolicyVersion
	if _, err := s.Receipts.PutTx(ctx, transaction, entry); err != nil {
		return zero, err
	}
	return result, nil
}
