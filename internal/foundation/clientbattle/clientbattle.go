// Package clientbattle carries what one stock HTTP request declared about the
// client battle engine from the protocol edge to the application layer
// (CLIENT_BATTLE_ROUTE_V3 ruling 3). The edge records the declaration
// unjudged; qualification stays at the request entrypoint that decides the
// route.
package clientbattle

import "context"

// HeaderName is the capability header the OTA battle hook adds to every stock
// request (CLIENT_BATTLE_ROUTE_V3 ruling 3 and section 8).
const HeaderName = "X-GXB-Battle"

// Request is the raw, unjudged carriage of one stock HTTP request.
type Request struct {
	// HeaderValues holds every X-GXB-Battle value in wire order. All values
	// are kept, so a duplicate stays visible to the parser instead of being
	// collapsed by the transport.
	HeaderValues []string
	// DeviceID is the device identifier the transport could attribute to this
	// request; empty when it knew none. Carrying it is not proof of anything:
	// context.WithoutCancel keeps context values, so a detached flight still
	// sees this value, and the value alone never authorizes the CLIENT route.
	DeviceID string
}

type contextKey struct{}

// WithRequest attaches the unjudged carriage to a request context.
func WithRequest(ctx context.Context, request Request) context.Context {
	copied := Request{DeviceID: request.DeviceID, HeaderValues: append([]string(nil), request.HeaderValues...)}
	return context.WithValue(ctx, contextKey{}, copied)
}

// FromContext returns the carriage the stock edge attached, if any. It is the
// application accessor: it answers what the request declared, never whether
// the client route is allowed.
func FromContext(ctx context.Context) (Request, bool) {
	request, ok := ctx.Value(contextKey{}).(Request)
	if !ok {
		return Request{}, false
	}
	request.HeaderValues = append([]string(nil), request.HeaderValues...)
	return request, true
}
