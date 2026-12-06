package auction

import (
	"context"
	"fmt"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/auction"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
)

type InfoRequest struct {
	AuctionType d.AuctionType
}

type LogRequest struct {
	AuctionType d.AuctionType
	Position    int64
}

type BidRequest struct {
	AuctionType d.AuctionType
	Position    int64
	Price       int64
}

// GetInfo answers MID 2336. Only the global auction is active in Profile 1
// (owner ruling 2026-12-06 #5d); the stock room hides its type switch
// (AuctionRoomWindow.lua:262), so the local type answers an empty list.
func (s Service) GetInfo(c context.Context, actor identity.ActorContext, request InfoRequest, op operation.Context) (map[string]any, error) {
	if !request.AuctionType.Valid() {
		return nil, d.ErrInvalid
	}
	return s.read(c, op, func(c context.Context, sc gen.TimedScope) (map[string]any, error) {
		if request.AuctionType != d.AuctionTypeGlobal {
			return map[string]any{"auction_list": []any{}}, nil
		}
		lots, err := s.Store.LatestLotsTx(c, sc.Tx, request.AuctionType, int(d.MaxPositions))
		if err != nil {
			return nil, err
		}
		return map[string]any{"auction_list": denseAuctionList(lots, sc.Operation.DecisionAt())}, nil
	})
}

// GetLog answers MID 2337 with the current lot's bid history, newest first.
func (s Service) GetLog(c context.Context, actor identity.ActorContext, request LogRequest, op operation.Context) (map[string]any, error) {
	if !request.AuctionType.Valid() || request.Position < 1 || request.Position > d.MaxPositions {
		return nil, d.ErrInvalid
	}
	return s.read(c, op, func(c context.Context, sc gen.TimedScope) (map[string]any, error) {
		if request.AuctionType != d.AuctionTypeGlobal {
			return map[string]any{"log_list": []any{}}, nil
		}
		lot, found, err := s.Store.LatestLotTx(c, sc.Tx, request.AuctionType, request.Position)
		if err != nil {
			return nil, err
		}
		if !found {
			return map[string]any{"log_list": []any{}}, nil
		}
		bids, err := s.Store.ListBidsTx(c, sc.Tx, lot.ID, BidLogLimit)
		if err != nil {
			return nil, err
		}
		rows := make([]any, 0, len(bids))
		for _, bid := range bids {
			rows = append(rows, map[string]any{
				"time":        bid.At.Unix(),
				"region":      bid.RegionName,
				"player_name": bid.PlayerName,
				"price":       bid.Price,
			})
		}
		return map[string]any{"log_list": rows}, nil
	})
}

// Bid answers MID 2338. The coarse lock order is lot 480, the displaced
// bidder's mail namespace 610, the bidder's I5 debit suffix 700/720.
func (s Service) Bid(c context.Context, actor identity.ActorContext, request BidRequest, op operation.Context) (map[string]any, error) {
	if !request.AuctionType.Valid() || request.Position < 1 || request.Position > d.MaxPositions || request.Price <= 0 {
		return nil, d.ErrInvalid
	}
	if request.AuctionType != d.AuctionTypeGlobal {
		return nil, d.ErrRefused
	}
	requestBody := map[string]any{"auction_type": int64(request.AuctionType), "auction_pos": request.Position, "price": request.Price}
	return s.execute(c, actor, op, requestBody, func(c context.Context, sc gen.TimedScope) (map[string]any, error) {
		now := sc.Operation.DecisionAt().UTC()
		profile, found, err := s.Directory.ProfileTx(c, sc.Tx, actor.PlayerID)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, d.ErrUnavailable
		}
		region, err := s.Servers.ServerNameTx(c, sc.Tx, actor.LogicalServerID)
		if err != nil {
			return nil, err
		}
		lot, found, err := s.Store.LockLotTx(c, sc.Tx, request.AuctionType, request.Position)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, d.ErrRefused
		}
		if err = lot.ValidateBid(request.Price, now); err != nil {
			return nil, err
		}
		delta, err := lot.EscrowDelta(actor.PlayerID, request.Price)
		if err != nil {
			return nil, err
		}
		key, err := currencyKey(lot.Currency)
		if err != nil {
			return nil, err
		}
		displaced, displacedPrice := lot.CurrentBuyer, lot.EscrowReleased()
		if displaced.Valid() && displaced != actor.PlayerID {
			if err = s.Mail.LockRecipientsTx(c, sc.Tx, []identity.PlayerID{displaced}); err != nil {
				return nil, err
			}
		}
		prepared, err := s.Debiter.PrepareMaterialDebitTx(c, sc.Tx, actor.PlayerID, appi5.MaterialCost{
			Scalars:       []appi5.ScalarMaterialCost{{ResourceKey: key, Amount: delta}},
			NonQualifying: true,
		}, sc.Operation.Operation())
		if err != nil {
			return nil, err
		}
		if displaced.Valid() && displaced != actor.PlayerID {
			if _, _, err = s.Mail.DeliverTx(c, sc.Tx, refundMail(lot, displaced, displacedPrice, key, now)); err != nil {
				return nil, err
			}
		}
		if _, err = s.Debiter.ApplyMaterialDebitTx(c, sc.Tx, prepared); err != nil {
			return nil, err
		}
		lot.CurrentPrice = request.Price
		lot.CurrentBuyer = actor.PlayerID
		lot.CurrentBuyerName = profile.Name
		lot.Revision++
		lot.UpdatedAt = now
		if err = s.Store.SaveLotTx(c, sc.Tx, lot); err != nil {
			return nil, err
		}
		if err = s.Store.InsertBidTx(c, sc.Tx, d.Bid{LotID: lot.ID, Revision: lot.Revision, PlayerID: actor.PlayerID,
			PlayerName: profile.Name, RegionName: region, Price: request.Price, At: now}); err != nil {
			return nil, err
		}
		return map[string]any{"auction_info": auctionInfo(lot, now)}, nil
	})
}

// refundMail is the displaced bidder's unique refund entitlement. The source
// key is the displaced lot revision, so a retry of the displacing bid cannot
// refund twice (D08 separate refund identity).
func refundMail(lot d.Lot, bidder identity.PlayerID, amount int64, currencyKey string, at time.Time) appi5.SettlementMailRequest {
	return appi5.SettlementMailRequest{
		Recipient:     bidder,
		SourceKind:    "AUCTION_REFUND",
		SourceKey:     fmt.Sprintf("lot:%d:%d", lot.ID, lot.Revision),
		Title:         "Auction refund",
		Sender:        "Auction House",
		Body:          "You were outbid. Your escrowed bid is attached.",
		PolicyVersion: d.PolicyID,
		Lines: []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: currencyKey, Amount: amount,
			Metadata: map[string]string{grant.MetadataNonQualifying: "true"}}},
		At: at,
	}
}
