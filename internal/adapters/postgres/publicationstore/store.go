package publicationstore

import (
	"context"
	"encoding/json"
	"errors"
	"gxb.local/backend/v2/internal/domain/identity"
	pub "gxb.local/backend/v2/internal/domain/publication"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
	"time"
)

type Store struct{}

func (Store) InstallTx(c context.Context, t tx.Tx, s pub.Set, digest string) error {
	source := s.Source
	if source == "" {
		source = pub.SourceManual
	}
	tag, e := t.Exec(c, `INSERT INTO publication_sets(set_id,family,server_id,starts_at,ends_at,input_digest,source) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(set_id) DO NOTHING`, s.ID.String(), s.Family, s.ServerID, s.StartsAt, s.EndsAt, digest, source)
	if e != nil {
		return e
	}
	var stored string
	if e = t.QueryRow(c, `SELECT input_digest FROM publication_sets WHERE set_id=$1`, s.ID.String()).Scan(&stored); e != nil {
		return e
	}
	if stored != digest {
		return pub.ErrRevisionConflict
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	for pos, item := range s.Items {
		b, version, e := payload.Encode(item)
		if e != nil {
			return e
		}
		var wire any
		if item.Board != nil {
			wire = item.Board.ID
		}
		if _, e = t.Exec(c, `INSERT INTO publication_items(set_id,position,board_wire_id,payload,payload_version) VALUES($1,$2,$3,$4::jsonb,$5)`, s.ID.String(), pos, wire, string(b), version); e != nil {
			return e
		}
	}
	return nil
}
func (Store) SelectTx(c context.Context, q tx.Queryer, family string, server identity.LogicalServerID, at time.Time) (pub.Set, bool, error) {
	s, found, e := selectSet(c, q, family, server, at, "")
	if e != nil || !found {
		return pub.Set{}, false, e
	}
	visible := (s.EndsAt == nil || at.Before(*s.EndsAt)) && len(s.Items) > 0
	return s, visible, nil
}

// ManualSetTx reads the manual revision the operator's entries come from, so an
// automatic set can keep them first.
func (Store) ManualSetTx(c context.Context, q tx.Queryer, family string, server identity.LogicalServerID, at time.Time) (pub.Set, bool, error) {
	return selectSet(c, q, family, server, at, pub.SourceManual)
}

// AutomaticSetTx reads the newest automatic revision of one server and family,
// so a recompute with unchanged entries writes nothing.
func (Store) AutomaticSetTx(c context.Context, q tx.Queryer, family string, server identity.LogicalServerID, at time.Time) (pub.Set, bool, error) {
	return selectSet(c, q, family, server, at, pub.SourceAutomatic)
}

func selectSet(c context.Context, q tx.Queryer, family string, server identity.LogicalServerID, at time.Time, source string) (pub.Set, bool, error) {
	var raw []byte
	e := q.QueryRow(c, `SELECT COALESCE((SELECT jsonb_build_object('id',s.set_id,'family',s.family,'server_id',s.server_id,'starts_at',s.starts_at,'ends_at',s.ends_at,'source',s.source,'items',COALESCE((SELECT jsonb_agg(i.payload ORDER BY i.position) FROM publication_items i WHERE i.set_id=s.set_id),'[]'::jsonb),'item_versions',COALESCE((SELECT jsonb_agg(i.payload_version ORDER BY i.position) FROM publication_items i WHERE i.set_id=s.set_id),'[]'::jsonb)) FROM publication_sets s WHERE s.family=$1 AND s.source=COALESCE(NULLIF($4,''),s.source) AND s.server_id IN(0,$2) AND s.starts_at<=$3 AND ($4='' OR s.ends_at IS NULL OR s.ends_at>$3) ORDER BY (s.server_id<>0) DESC,s.starts_at DESC,s.install_sequence DESC LIMIT 1),'null'::jsonb)`, family, int32(server), at, source).Scan(&raw)
	if e != nil {
		return pub.Set{}, false, e
	}
	if string(raw) == "null" {
		return pub.Set{}, false, nil
	}
	var wire struct {
		ID       ids.UUID          `json:"id"`
		Family   string            `json:"family"`
		ServerID int32             `json:"server_id"`
		StartsAt time.Time         `json:"starts_at"`
		EndsAt   *time.Time        `json:"ends_at"`
		Source   string            `json:"source"`
		Payloads []json.RawMessage `json:"items"`
		Versions []int16           `json:"item_versions"`
	}
	if e = json.Unmarshal(raw, &wire); e != nil {
		return pub.Set{}, false, e
	}
	if len(wire.Payloads) != len(wire.Versions) {
		return pub.Set{}, false, pub.ErrInvalid
	}
	s := pub.Set{ID: wire.ID, Family: wire.Family, ServerID: wire.ServerID, StartsAt: wire.StartsAt, EndsAt: wire.EndsAt, Source: wire.Source, Items: make([]pub.Item, 0, len(wire.Payloads))}
	for index, itemPayload := range wire.Payloads {
		var item pub.Item
		if e = payload.Decode("publication_items", wire.Versions[index], itemPayload, &item); e != nil {
			return pub.Set{}, false, e
		}
		s.Items = append(s.Items, item)
	}
	if e = s.Validate(); e != nil {
		return pub.Set{}, false, e
	}
	return s, true, nil
}

func (Store) HiddenActivitiesTx(c context.Context, q tx.Queryer, server identity.LogicalServerID) ([]int64, error) {
	var raw []byte
	if e := q.QueryRow(c, `SELECT COALESCE(jsonb_agg(activity_id ORDER BY activity_id),'[]'::jsonb) FROM publication_auto_hidden WHERE server_id=$1`, int32(server)).Scan(&raw); e != nil {
		return nil, e
	}
	var hidden []int64
	if e := json.Unmarshal(raw, &hidden); e != nil {
		return nil, e
	}
	return hidden, nil
}

func (Store) HideActivityTx(c context.Context, t tx.Tx, server identity.LogicalServerID, activityID int64, at time.Time) error {
	_, e := t.Exec(c, `INSERT INTO publication_auto_hidden(server_id,activity_id,hidden_at) VALUES($1,$2,$3) ON CONFLICT(server_id,activity_id) DO NOTHING`, int32(server), activityID, at)
	return e
}

func (Store) ShowActivityTx(c context.Context, t tx.Tx, server identity.LogicalServerID, activityID int64) error {
	_, e := t.Exec(c, `DELETE FROM publication_auto_hidden WHERE server_id=$1 AND activity_id=$2`, int32(server), activityID)
	return e
}
func (Store) MarkerTx(c context.Context, q tx.Queryer, p identity.PlayerID, s ids.UUID) (bool, error) {
	var found bool
	e := q.QueryRow(c, `SELECT EXISTS(SELECT 1 FROM publication_picture_reads WHERE player_id=$1 AND set_id=$2)`, int64(p), s.String()).Scan(&found)
	return found, e
}
func (Store) LockMarkerTx(c context.Context, t tx.Tx, p identity.PlayerID, s ids.UUID) error {
	// Root315 already held by the application. The scalar subquery permits absence without manufacturing a marker.
	var at *time.Time
	return t.QueryRow(c, `SELECT (SELECT read_at FROM publication_picture_reads WHERE player_id=$1 AND set_id=$2 FOR UPDATE)`, int64(p), s.String()).Scan(&at)
}
func (Store) MarkTx(c context.Context, t tx.Tx, p identity.PlayerID, s ids.UUID, at time.Time) error {
	_, e := t.Exec(c, `INSERT INTO publication_picture_reads(player_id,set_id,read_at) VALUES($1,$2,$3) ON CONFLICT(player_id,set_id) DO NOTHING`, int64(p), s.String(), at)
	return e
}
func (Store) CheckSchema(c context.Context, q tx.Queryer) error {
	var ok bool
	e := q.QueryRow(c, `SELECT to_regclass('publication_sets') IS NOT NULL AND to_regclass('publication_items') IS NOT NULL AND to_regclass('publication_picture_reads') IS NOT NULL AND to_regclass('publication_auto_hidden') IS NOT NULL`).Scan(&ok)
	if e != nil {
		return e
	}
	if !ok {
		return errors.New("PUBLICATION_V1 schema unavailable")
	}
	return nil
}
