package operatorapi

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	appgmquestion "gxb.local/backend/v2/internal/application/gmquestion"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/foundation/ids"
)

type fakeGMInbox struct {
	filter appgmquestion.InboxFilter
	err    error
}

func (service *fakeGMInbox) Inbox(_ context.Context, filter appgmquestion.InboxFilter) (appgmquestion.InboxPage, error) {
	service.filter = filter
	return appgmquestion.InboxPage{Questions: []appgmquestion.InboxRow{}}, service.err
}

func TestGMListParsesTheBoundedFiltersAndCursor(t *testing.T) {
	operation, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	askedAt := time.Unix(1700000000, 0).UTC()
	cursor := askedAt.Format(time.RFC3339Nano) + "|" + operation.String()
	service := &fakeGMInbox{}
	handler := GMList(service)
	if _, err := handler(context.Background(), url.Values{
		"status":    {"unanswered"},
		"server_id": {"1"},
		"player_id": {"125001"},
		"limit":     {"25"},
		"cursor":    {cursor},
	}); err != nil {
		t.Fatal(err)
	}
	if service.filter.Status != "unanswered" || service.filter.ServerID != 1 || service.filter.PlayerID != 125001 || service.filter.Limit != 25 {
		t.Fatalf("filter = %+v", service.filter)
	}
	if service.filter.Cursor == nil || !service.filter.Cursor.AskedAt.Equal(askedAt) || service.filter.Cursor.Operation != operation {
		t.Fatalf("cursor = %+v", service.filter.Cursor)
	}
	for name, values := range map[string]url.Values{
		"server": {"server_id": {"0"}},
		"player": {"player_id": {"-1"}},
		"limit":  {"limit": {"abc"}},
		"cursor": {"cursor": {"not-a-position"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := handler(context.Background(), values)
			var refusal *operator.Refusal
			if !errors.As(err, &refusal) || refusal.Code != operator.CodeReadInvalid {
				t.Fatalf("err = %v", err)
			}
		})
	}
	if _, err := handler(context.Background(), url.Values{}); err != nil {
		t.Fatalf("an empty query is the default first page: %v", err)
	}
}
