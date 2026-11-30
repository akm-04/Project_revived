package combat

import (
	"errors"

	d "gxb.local/backend/v2/internal/domain/combat"
)

// IsClientBattleRequired reports whether err is the typed client battle
// deferral, including through errors.Join and %w wrapping. Handlers use this
// one helper so no site copies the check or translates the deferral.
func IsClientBattleRequired(err error) bool {
	return errors.Is(err, d.ErrClientBattleRequired)
}
