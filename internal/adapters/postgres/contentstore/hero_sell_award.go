package contentstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"gxb.local/backend/v2/internal/content/builtin"
	"gxb.local/backend/v2/internal/content/registry"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// heroSellAwardCatalogTx reads the pinned MID 1051 reverse index that belongs
// to the caller's content revision. The revision manifest names the artifact
// digest, so a row that does not match it is refused.
func heroSellAwardCatalogTx(ctx context.Context, q tx.Queryer, revision, artifactSHA string) (itemsenergy.HeroSellAwardCatalog, error) {
	var out itemsenergy.HeroSellAwardCatalog
	var raw string
	var version int16
	if err := q.QueryRow(ctx, `SELECT payload::text, payload_version FROM content_hero_sell_award_catalogs WHERE revision_id=$1`, revision).Scan(&raw, &version); err != nil {
		return out, err
	}
	var generic any
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		return out, err
	}
	canonical, err := json.Marshal(generic)
	if err != nil {
		return out, err
	}
	hash := sha256.Sum256(append(canonical, 10))
	if hex.EncodeToString(hash[:]) != artifactSHA {
		return out, itemsenergy.ErrUnavailable
	}
	var dto builtin.HeroSellAwardCatalog
	if err = payload.Decode("content_hero_sell_award_catalogs", version, []byte(raw), &dto); err != nil {
		return out, err
	}
	if err = dto.Validate(); err != nil {
		return out, itemsenergy.ErrUnavailable
	}
	out = itemsenergy.HeroSellAwardCatalog{Revision: revision, Gifts: make(map[int64]itemsenergy.HeroSellAward, len(dto.Gifts))}
	for _, gift := range dto.Gifts {
		out.Gifts[gift.GiftID] = itemsenergy.HeroSellAward{
			GiftID: gift.GiftID, Owners: append([]int64(nil), gift.Owners...),
			Items: append([]int64(nil), gift.Items...), ItemNums: append([]int64(nil), gift.ItemNums...),
			Crystal: gift.Crystal, Mana: gift.Mana, ArenaCoin: gift.ArenaCoin, MarchCoin: gift.MarchCoin,
			FriendshipCoin: gift.FriendshipCoin, Energy: gift.Energy, SpiritEnergy: gift.SpiritEnergy, Exp: gift.Exp,
		}
	}
	return out, out.Validate()
}

func (Store) InsertHeroSellAward(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, err := t.Exec(ctx, `INSERT INTO content_hero_sell_award_catalogs(revision_id,payload,payload_version)VALUES($1,$2::jsonb,$3)`, b.RevisionID(), string(b.HeroSellAwardJSON()), payload.Current)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

const verifyHeroSellAwardSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_hero_sell_award_catalogs WHERE revision_id=$1`
