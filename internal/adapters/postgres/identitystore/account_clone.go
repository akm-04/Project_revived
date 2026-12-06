package identitystore

import (
	"context"

	appidentity "gxb.local/backend/v2/internal/application/identitylifecycle"
	"gxb.local/backend/v2/internal/application/playerdata"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// CloneLoginExistsTx reads the normalized login key without locking it.
func (store Store) CloneLoginExistsTx(ctx context.Context, query tx.Queryer, login string) (bool, error) {
	record, err := store.FindSDKLoginTx(ctx, query, appidentity.NormalizeSDKLogin(login))
	if err != nil {
		return false, err
	}
	return record != nil, nil
}

// CreateCloneAccountTx writes the new SDK account and its password login in the
// caller's transaction (G51-F F1/F2), reusing the login store's own inserts.
func (store Store) CreateCloneAccountTx(ctx context.Context, transaction tx.Tx, account playerdata.CloneAccount, login, password string) (bool, error) {
	algorithm, iterations, salt, hash, err := appidentity.HashSDKPassword(password)
	if err != nil {
		return false, err
	}
	record := appidentity.SDKAccountRecord{
		ID:        account.ID,
		UID:       account.UID,
		Kind:      account.Kind,
		Username:  account.Username,
		Active:    true,
		CreatedAt: account.CreatedAt,
	}
	if err := store.InsertSDKAccountTx(ctx, transaction, record); err != nil {
		return false, err
	}
	loginRecord := appidentity.SDKLoginRecord{
		Normalized:        appidentity.NormalizeSDKLogin(login),
		Display:           login,
		Account:           record,
		Algorithm:         algorithm,
		Iterations:        iterations,
		SaltHex:           salt,
		HashHex:           hash,
		CreatedAt:         account.CreatedAt,
		PasswordChangedAt: account.CreatedAt,
	}
	return store.InsertSDKLoginTx(ctx, transaction, loginRecord)
}
