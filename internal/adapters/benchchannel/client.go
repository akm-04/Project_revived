// Package benchchannel is the API process's end of the L2 phase-timing
// harness channel: it asks the realtime process whether a bench account has a
// live World session and hands it MID 9902 job batches. The channel is
// loopback-only and token-authenticated; absent configuration keeps the bench
// unavailable instead of falling back to another transport.
package benchchannel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
)

// Client speaks the realtime process's harness channel.
type Client struct {
	URL   string
	Token string
	HTTP  *http.Client
}

var _ appcombat.BenchDelivery = Client{}

type probeRequest struct {
	AccountID string `json:"account_id"`
	Probe     bool   `json:"probe"`
}

type pushRequest struct {
	AccountID string                   `json:"account_id"`
	BenchID   string                   `json:"bench_id"`
	JIT       string                   `json:"jit"`
	Jobs      []appcombat.BenchJobWire `json:"jobs"`
}

type reply struct {
	Online          bool   `json:"online"`
	PlayerID        int64  `json:"player_id"`
	LogicalServerID int64  `json:"logical_server_id"`
	Pushed          int    `json:"pushed"`
	Error           string `json:"error"`
}

// Target reports the account's live bench session.
func (client Client) Target(ctx context.Context, accountID string) (appcombat.BenchTarget, bool, error) {
	var answer reply
	if err := client.call(ctx, probeRequest{AccountID: accountID, Probe: true}, &answer); err != nil {
		return appcombat.BenchTarget{}, false, err
	}
	if !answer.Online {
		return appcombat.BenchTarget{}, false, nil
	}
	target := appcombat.BenchTarget{AccountID: accountID, PlayerID: answer.PlayerID, LogicalServerID: answer.LogicalServerID}
	if target.PlayerID <= 0 || target.LogicalServerID <= 0 {
		return appcombat.BenchTarget{}, false, errors.New("bench channel returned an incomplete live session")
	}
	return target, true, nil
}

// Push delivers one batch and requires the realtime process to have written it.
func (client Client) Push(ctx context.Context, target appcombat.BenchTarget, batch appcombat.BenchPush) error {
	if !target.Online() {
		return errors.New("bench target is not a live session")
	}
	var answer reply
	request := pushRequest{AccountID: target.AccountID, BenchID: batch.BenchID, JIT: string(batch.JIT), Jobs: batch.Jobs}
	if err := client.call(ctx, request, &answer); err != nil {
		return err
	}
	if answer.Error != "" {
		return fmt.Errorf("bench push refused: %s", answer.Error)
	}
	if !answer.Online {
		return errors.New("bench target session is gone")
	}
	if answer.Pushed != len(batch.Jobs) {
		return fmt.Errorf("bench push wrote %d of %d jobs", answer.Pushed, len(batch.Jobs))
	}
	return nil
}

func (client Client) call(ctx context.Context, request any, answer *reply) error {
	if client.URL == "" || client.Token == "" {
		return d.ErrBenchUnavailable
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	httpClient := client.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	endpoint := strings.TrimRight(client.URL, "/") + stockruntime.BenchPushPath
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set(stockruntime.BenchPushTokenHeader, client.Token)
	response, err := httpClient.Do(httpRequest)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("bench channel status %d: %s", response.StatusCode, strings.TrimSpace(string(payload)))
	}
	return json.Unmarshal(payload, answer)
}
