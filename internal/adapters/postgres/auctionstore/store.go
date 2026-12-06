// Package auctionstore persists auction_lots and auction_bids. Lots are
// global (cross-server), so no row is scoped by logical server.
package auctionstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/auction"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type Store struct{}

const lotColumns = `lot_id,auction_type,position,item_id,item_num,currency_type,start_price,current_price,
	current_buyer,current_buyer_name,start_at,end_at,status,revision,created_at,updated_at`

type lotJSON struct {
	LotID            int64     `json:"lot_id"`
	AuctionType      int64     `json:"auction_type"`
	Position         int64     `json:"position"`
	ItemID           int64     `json:"item_id"`
	ItemNum          int64     `json:"item_num"`
	CurrencyType     int64     `json:"currency_type"`
	StartPrice       int64     `json:"start_price"`
	CurrentPrice     int64     `json:"current_price"`
	CurrentBuyer     *int64    `json:"current_buyer"`
	CurrentBuyerName string    `json:"current_buyer_name"`
	StartAt          time.Time `json:"start_at"`
	EndAt            time.Time `json:"end_at"`
	Status           string    `json:"status"`
	Revision         int64     `json:"revision"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (raw lotJSON) lot() d.Lot {
	lot := d.Lot{ID: raw.LotID, AuctionType: d.AuctionType(raw.AuctionType), Position: raw.Position,
		ItemID: raw.ItemID, ItemNum: raw.ItemNum, Currency: d.CurrencyType(raw.CurrencyType),
		StartPrice: raw.StartPrice, CurrentPrice: raw.CurrentPrice, CurrentBuyerName: raw.CurrentBuyerName,
		StartAt: raw.StartAt.UTC(), EndAt: raw.EndAt.UTC(), Status: d.Status(raw.Status), Revision: raw.Revision,
		CreatedAt: raw.CreatedAt.UTC(), UpdatedAt: raw.UpdatedAt.UTC()}
	if raw.CurrentBuyer != nil {
		lot.CurrentBuyer = identity.PlayerID(*raw.CurrentBuyer)
	}
	return lot
}

type bidJSON struct {
	LotID      int64     `json:"lot_id"`
	Revision   int64     `json:"revision"`
	PlayerID   int64     `json:"player_id"`
	PlayerName string    `json:"player_name"`
	RegionName string    `json:"region_name"`
	Price      int64     `json:"price"`
	At         time.Time `json:"bid_at"`
}

func (raw bidJSON) bid() d.Bid {
	return d.Bid{LotID: raw.LotID, Revision: raw.Revision, PlayerID: identity.PlayerID(raw.PlayerID),
		PlayerName: raw.PlayerName, RegionName: raw.RegionName, Price: raw.Price, At: raw.At.UTC()}
}

func scanLot(scan func(...any) error) (d.Lot, error) {
	var raw lotJSON
	err := scan(&raw.LotID, &raw.AuctionType, &raw.Position, &raw.ItemID, &raw.ItemNum, &raw.CurrencyType,
		&raw.StartPrice, &raw.CurrentPrice, &raw.CurrentBuyer, &raw.CurrentBuyerName,
		&raw.StartAt, &raw.EndAt, &raw.Status, &raw.Revision, &raw.CreatedAt, &raw.UpdatedAt)
	if err != nil {
		return d.Lot{}, err
	}
	return raw.lot(), nil
}

// InsertLotTx writes one lot and returns it with its allocated id.
func (Store) InsertLotTx(c context.Context, t tx.Tx, lot d.Lot) (d.Lot, error) {
	if t == nil {
		return d.Lot{}, d.ErrInvalid
	}
	inserted, err := scanLot(t.QueryRow(c, `INSERT INTO auction_lots(auction_type,position,item_id,item_num,currency_type,start_price,current_price,
		current_buyer_name,start_at,end_at,status,revision,created_at,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,'',$8,$9,$10,$11,$12,$13) RETURNING `+lotColumns,
		int64(lot.AuctionType), lot.Position, lot.ItemID, lot.ItemNum, int64(lot.Currency),
		lot.StartPrice, lot.CurrentPrice, lot.StartAt.UTC(), lot.EndAt.UTC(), string(lot.Status),
		lot.Revision, lot.CreatedAt.UTC(), lot.UpdatedAt.UTC()).Scan)
	if isPositionBusy(err) {
		return d.Lot{}, d.ErrPositionBusy
	}
	return inserted, err
}

// LockLotTx locks the newest lot at one position for bidding.
func (Store) LockLotTx(c context.Context, t tx.Tx, auctionType d.AuctionType, position int64) (d.Lot, bool, error) {
	if t == nil {
		return d.Lot{}, false, d.ErrInvalid
	}
	return readLot(t.QueryRow(c, `SELECT `+lotColumns+` FROM auction_lots WHERE auction_type=$1 AND position=$2
		ORDER BY lot_id DESC LIMIT 1 FOR UPDATE`, int64(auctionType), position))
}

// LockLotByIDTx locks one lot for settlement or cancellation.
func (Store) LockLotByIDTx(c context.Context, t tx.Tx, lotID int64) (d.Lot, bool, error) {
	if t == nil || lotID <= 0 {
		return d.Lot{}, false, d.ErrInvalid
	}
	return readLot(t.QueryRow(c, `SELECT `+lotColumns+` FROM auction_lots WHERE lot_id=$1 FOR UPDATE`, lotID))
}

// SaveLotTx writes the bid state of a row already locked by the caller.
func (Store) SaveLotTx(c context.Context, t tx.Tx, lot d.Lot) error {
	if t == nil || lot.ID <= 0 {
		return d.ErrInvalid
	}
	var buyer *int64
	if lot.CurrentBuyer.Valid() {
		value := int64(lot.CurrentBuyer)
		buyer = &value
	}
	tag, err := t.Exec(c, `UPDATE auction_lots SET current_price=$2,current_buyer=$3,current_buyer_name=$4,
		status=$5,revision=$6,updated_at=$7 WHERE lot_id=$1`,
		lot.ID, lot.CurrentPrice, buyer, lot.CurrentBuyerName, string(lot.Status), lot.Revision, lot.UpdatedAt.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return d.ErrRefused
	}
	return nil
}

// LatestLotsTx returns the newest lot of each position, ordered by position.
func (Store) LatestLotsTx(c context.Context, q tx.Queryer, auctionType d.AuctionType, limit int) ([]d.Lot, error) {
	if q == nil || limit <= 0 {
		return nil, d.ErrInvalid
	}
	raw, err := readJSON(q.QueryRow(c, `SELECT COALESCE(jsonb_agg(row_to_json(entry) ORDER BY entry.position),'[]'::jsonb)::text
		FROM (SELECT DISTINCT ON (position) `+lotColumns+` FROM auction_lots
			WHERE auction_type=$1 ORDER BY position,lot_id DESC LIMIT $2) entry`, int64(auctionType), limit))
	if err != nil {
		return nil, err
	}
	var rows []lotJSON
	if err = json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.Lot, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.lot())
	}
	return out, nil
}

// LatestLotTx reads the newest lot at one position without locking it.
func (Store) LatestLotTx(c context.Context, q tx.Queryer, auctionType d.AuctionType, position int64) (d.Lot, bool, error) {
	if q == nil || position < 1 {
		return d.Lot{}, false, d.ErrInvalid
	}
	return readLot(q.QueryRow(c, `SELECT `+lotColumns+` FROM auction_lots
		WHERE auction_type=$1 AND position=$2 ORDER BY lot_id DESC LIMIT 1`, int64(auctionType), position))
}

// ListLotsTx lists lots newest first; auctionType 0 lists every type.
func (Store) ListLotsTx(c context.Context, q tx.Queryer, auctionType d.AuctionType, limit int) ([]d.Lot, error) {
	if q == nil || limit <= 0 {
		return nil, d.ErrInvalid
	}
	query := `SELECT COALESCE(jsonb_agg(row_to_json(entry) ORDER BY entry.lot_id DESC),'[]'::jsonb)::text
		FROM (SELECT ` + lotColumns + ` FROM auction_lots ORDER BY lot_id DESC LIMIT $1) entry`
	args := []any{limit}
	if auctionType != 0 {
		query = `SELECT COALESCE(jsonb_agg(row_to_json(entry) ORDER BY entry.lot_id DESC),'[]'::jsonb)::text
			FROM (SELECT ` + lotColumns + ` FROM auction_lots WHERE auction_type=$1 ORDER BY lot_id DESC LIMIT $2) entry`
		args = []any{int64(auctionType), limit}
	}
	raw, err := readJSON(q.QueryRow(c, query, args...))
	if err != nil {
		return nil, err
	}
	var rows []lotJSON
	if err = json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.Lot, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.lot())
	}
	return out, nil
}

// InsertBidTx appends one accepted bid revision.
func (Store) InsertBidTx(c context.Context, t tx.Tx, bid d.Bid) error {
	if t == nil || bid.LotID <= 0 || bid.Revision <= 0 || !bid.PlayerID.Valid() {
		return d.ErrInvalid
	}
	_, err := t.Exec(c, `INSERT INTO auction_bids(lot_id,revision,player_id,player_name,region_name,price,bid_at)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, bid.LotID, bid.Revision, int64(bid.PlayerID), bid.PlayerName, bid.RegionName, bid.Price, bid.At.UTC())
	return err
}

// ListBidsTx returns the newest bid revisions first.
func (Store) ListBidsTx(c context.Context, q tx.Queryer, lotID int64, limit int) ([]d.Bid, error) {
	if q == nil || lotID <= 0 || limit <= 0 {
		return nil, d.ErrInvalid
	}
	raw, err := readJSON(q.QueryRow(c, `SELECT COALESCE(jsonb_agg(row_to_json(entry) ORDER BY entry.revision DESC),'[]'::jsonb)::text
		FROM (SELECT lot_id,revision,player_id,player_name,region_name,price,bid_at FROM auction_bids
			WHERE lot_id=$1 ORDER BY revision DESC LIMIT $2) entry`, lotID, limit))
	if err != nil {
		return nil, err
	}
	var rows []bidJSON
	if err = json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.Bid, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.bid())
	}
	return out, nil
}

type lotScanner interface {
	Scan(...any) error
}

func readLot(row lotScanner) (d.Lot, bool, error) {
	lot, err := scanLot(row.Scan)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.Lot{}, false, nil
	}
	if err != nil {
		return d.Lot{}, false, err
	}
	return lot, true, nil
}

func readJSON(row lotScanner) (string, error) {
	var raw string
	err := row.Scan(&raw)
	return raw, err
}

func isPositionBusy(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "auction_lots_open_position"
}
