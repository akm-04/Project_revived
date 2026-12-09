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
	"net"
	"net/http"
	"net/url"
	"strings"

	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
)

// ValidateURL accepts only the destination the channel may reach: plain http
// (the channel is loopback and never TLS), no userinfo, and a host that is a
// literal loopback address or "localhost". A name is never resolved, so a
// configuration mistake cannot carry the bench token off this host.
func ValidateURL(raw string) error {
	if raw == "" {
		return d.ErrBenchUnavailable
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("bench channel URL: %w", err)
	}
	if parsed.Scheme != "http" {
		return fmt.Errorf("bench channel URL must use http, not %q", parsed.Scheme)
	}
	if parsed.User != nil {
		return errors.New("bench channel URL must carry no userinfo")
	}
	host := parsed.Hostname()
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return nil
	}
	return fmt.Errorf("bench channel host %q is not loopback", host)
}

// refuseBenchRedirect keeps the token at the destination ValidateURL accepted:
// the redirect response is handed back to the caller, which refuses a non-200
// status instead of following it to an unchecked address.
func refuseBenchRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Client speaks the realtime process's harness channel.
type Client struct {
	URL   string
	Token string
	HTTP  *http.Client
}

var _ appcombat.BenchDelivery = Client{}

type probeRequest struct {
	AccountID string `json:"account_id,omitempty"`
	PlayerID  int64  `json:"player_id,omitempty"`
	ServerID  int64  `json:"server_id,omitempty"`
	Probe     bool   `json:"probe"`
}

type pushRequest struct {
	AccountID string                   `json:"account_id"`
	BenchID   string                   `json:"bench_id"`
	JIT       string                   `json:"jit"`
	Total     int                      `json:"total_jobs,omitempty"`
	Jobs      []appcombat.BenchJobWire `json:"jobs"`
}

type reply struct {
	Online          bool   `json:"online"`
	AccountID       string `json:"account_id"`
	PlayerID        int64  `json:"player_id"`
	LogicalServerID int64  `json:"logical_server_id"`
	ContextID       string `json:"context_id"`
	Pushed          int    `json:"pushed"`
	Error           string `json:"error"`
}

// Target reports the player's (or account's) live bench session. A player
// selection is resolved by the realtime process to its account and context.
func (client Client) Target(ctx context.Context, query appcombat.BenchTargetQuery) (appcombat.BenchTarget, bool, error) {
	var answer reply
	if err := client.call(ctx, probeRequest{AccountID: query.AccountID, PlayerID: query.PlayerID, ServerID: query.ServerID, Probe: true}, &answer); err != nil {
		return appcombat.BenchTarget{}, false, err
	}
	if !answer.Online {
		return appcombat.BenchTarget{}, false, nil
	}
	accountID := answer.AccountID
	if accountID == "" {
		accountID = query.AccountID
	}
	target := appcombat.BenchTarget{AccountID: accountID, PlayerID: answer.PlayerID, LogicalServerID: answer.LogicalServerID, ContextID: answer.ContextID}
	if !target.Online() {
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
	request := pushRequest{AccountID: target.AccountID, BenchID: batch.BenchID, JIT: string(batch.JIT), Total: batch.Total, Jobs: batch.Jobs}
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
	if client.Token == "" {
		return d.ErrBenchUnavailable
	}
	if err := ValidateURL(client.URL); err != nil {
		return err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	httpClient := http.Client{}
	if client.HTTP != nil {
		httpClient = *client.HTTP
	}
	httpClient.CheckRedirect = refuseBenchRedirect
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
