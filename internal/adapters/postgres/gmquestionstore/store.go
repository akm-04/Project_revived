package gmquestionstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	domain "gxb.local/backend/v2/internal/domain/gmquestion"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type Store struct{}

func (Store) InsertQuestionTx(ctx context.Context, transaction tx.Tx, question domain.Question) error {
	if transaction == nil || question.Validate() != nil {
		return domain.ErrQuestion
	}
	effect, err := transaction.Exec(ctx, "INSERT INTO player_gm_questions(operation_id,player_id,logical_server_id,message,asked_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(operation_id) DO NOTHING", question.Operation.String(), int64(question.Player), int32(question.Server), question.Message, question.AskedAt.UTC())
	if err != nil {
		return err
	}
	if effect == nil || effect.RowsAffected() != 1 {
		return errors.New("gm question: operation already exists without recovered receipt")
	}
	return nil
}

// ListThreadsTx reads the bounded inbox MID 4 and the operator read share,
// newest first with the answer joined. A zero player or server means any; the
// caller's filter decides the scope.
func (Store) ListThreadsTx(ctx context.Context, query tx.Queryer, filter domain.ThreadFilter) ([]domain.Thread, error) {
	if query == nil || filter.Validate() != nil {
		return nil, domain.ErrQuestion
	}
	var player, server int64
	if filter.Player != 0 {
		player = int64(filter.Player)
	}
	if filter.Server != 0 {
		server = int64(filter.Server)
	}
	var operation, beforeOperation any
	if filter.Operation != nil {
		operation = filter.Operation.String()
	}
	var beforeTime any
	if filter.Before != nil {
		beforeTime = filter.Before.AskedAt.UTC()
		beforeOperation = filter.Before.Operation.String()
	}
	var raw string
	err := query.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('Operation',q.operation_id::text,'Player',q.player_id,'Server',q.logical_server_id,'Message',q.message,'AskedAt',q.asked_at,'Answered',a.question_id IS NOT NULL,'AnswerMessage',a.message,'AnsweredAt',a.answered_at,'AnswerCommand',a.answered_command,'Automatic',a.automatic) ORDER BY q.asked_at DESC,q.operation_id DESC),'[]'::jsonb)::text FROM (SELECT operation_id,player_id,logical_server_id,message,asked_at FROM player_gm_questions q0 WHERE ($1=0 OR q0.player_id=$1) AND ($2=0 OR q0.logical_server_id=$2) AND ($3::boolean IS NULL OR (EXISTS (SELECT 1 FROM player_gm_answers a0 WHERE a0.question_id=q0.operation_id))=$3) AND ($4::uuid IS NULL OR q0.operation_id=$4) AND ($5::timestamptz IS NULL OR (q0.asked_at,q0.operation_id)<($5,$6::uuid)) ORDER BY q0.asked_at DESC,q0.operation_id DESC LIMIT $7) q LEFT JOIN player_gm_answers a ON a.question_id=q.operation_id`, player, server, filter.Answered, operation, beforeTime, beforeOperation, filter.Limit).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var records []struct {
		Operation     string
		Player        int64
		Server        int32
		Message       string
		AskedAt       time.Time
		Answered      bool
		AnswerMessage *string
		AnsweredAt    *time.Time
		AnswerCommand *string
		Automatic     *bool
	}
	if err := json.Unmarshal([]byte(raw), &records); err != nil {
		return nil, err
	}
	if len(records) > filter.Limit {
		return nil, domain.ErrQuestion
	}
	threads := make([]domain.Thread, 0, len(records))
	seen := make(map[ids.UUID]bool, len(records))
	for _, record := range records {
		identifier, err := ids.ParseUUID(record.Operation)
		if err != nil {
			return nil, err
		}
		question := domain.Question{Operation: identifier, Player: identity.PlayerID(record.Player), Server: identity.LogicalServerID(record.Server), Message: record.Message, AskedAt: record.AskedAt.UTC()}
		if question.Validate() != nil || seen[identifier] {
			return nil, domain.ErrQuestion
		}
		seen[identifier] = true
		thread := domain.Thread{Question: question}
		if record.Answered {
			if record.AnswerMessage == nil || record.AnsweredAt == nil || record.AnswerCommand == nil || record.Automatic == nil {
				return nil, domain.ErrQuestion
			}
			answer := domain.Answer{Question: identifier, Message: *record.AnswerMessage, AnsweredAt: record.AnsweredAt.UTC(), Command: *record.AnswerCommand, Automatic: *record.Automatic}
			if answer.Validate() != nil {
				return nil, domain.ErrQuestion
			}
			thread.Answer = &answer
		}
		threads = append(threads, thread)
	}
	return threads, nil
}

// InsertAnswerTx writes or replaces one question's answer. Replacing is the
// operator decision: the command audit row keeps the answer it displaced.
func (Store) InsertAnswerTx(ctx context.Context, transaction tx.Tx, answer domain.Answer) error {
	if transaction == nil || answer.Validate() != nil {
		return domain.ErrAnswer
	}
	_, err := transaction.Exec(ctx, "INSERT INTO player_gm_answers(question_id,message,answered_at,answered_command,automatic) VALUES($1,$2,$3,$4,$5) ON CONFLICT(question_id) DO UPDATE SET message=EXCLUDED.message,answered_at=EXCLUDED.answered_at,answered_command=EXCLUDED.answered_command,automatic=EXCLUDED.automatic", answer.Question.String(), answer.Message, answer.AnsweredAt.UTC(), answer.Command, answer.Automatic)
	return err
}

// CatcherSettingTx reads the one global catcher switch.
func (Store) CatcherSettingTx(ctx context.Context, query tx.Queryer) (domain.CatcherSetting, error) {
	if query == nil {
		return domain.CatcherSetting{}, domain.ErrCatcher
	}
	var mode, command, allowed string
	var updatedAt time.Time
	if err := query.QueryRow(ctx, "SELECT mode,allowed_uids::text,updated_command,updated_at FROM gm_catcher_mode WHERE singleton").Scan(&mode, &allowed, &command, &updatedAt); err != nil {
		return domain.CatcherSetting{}, err
	}
	setting := domain.CatcherSetting{Mode: mode, UpdatedAt: updatedAt.UTC(), Command: command}
	if err := json.Unmarshal([]byte(allowed), &setting.AllowedUIDs); err != nil {
		return domain.CatcherSetting{}, err
	}
	if setting.Validate() != nil {
		return domain.CatcherSetting{}, domain.ErrCatcher
	}
	return setting, nil
}

// SaveCatcherSettingTx replaces the one global catcher switch.
func (Store) SaveCatcherSettingTx(ctx context.Context, transaction tx.Tx, setting domain.CatcherSetting) error {
	if transaction == nil || setting.Validate() != nil {
		return domain.ErrCatcher
	}
	allowedUIDs := setting.AllowedUIDs
	if allowedUIDs == nil {
		allowedUIDs = []string{}
	}
	allowed, err := json.Marshal(allowedUIDs)
	if err != nil {
		return err
	}
	effect, err := transaction.Exec(ctx, "UPDATE gm_catcher_mode SET mode=$1,allowed_uids=$2::jsonb,updated_command=$3,updated_at=$4 WHERE singleton", setting.Mode, string(allowed), setting.Command, setting.UpdatedAt.UTC())
	if err != nil {
		return err
	}
	if effect == nil || effect.RowsAffected() != 1 {
		return errors.New("gm question: catcher setting row missing")
	}
	return nil
}
