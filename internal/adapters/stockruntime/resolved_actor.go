package stockruntime

import (
	"context"
	"time"

	apprealtime "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/identity"
)

type resolvedActorKey struct{}

type resolvedActor struct {
	bearer string
	actor  identity.ActorContext
}

// withResolvedActor binds an actor to the exact bearer it was resolved from, so
// only the same credential can read it back.
func withResolvedActor(ctx context.Context, bearer string, actor identity.ActorContext) context.Context {
	return context.WithValue(ctx, resolvedActorKey{}, resolvedActor{bearer: bearer, actor: actor})
}

func resolvedActorFor(ctx context.Context, bearer string) (identity.ActorContext, bool) {
	if bearer == "" {
		return identity.ActorContext{}, false
	}
	saved, ok := ctx.Value(resolvedActorKey{}).(resolvedActor)
	if !ok || saved.bearer != bearer {
		return identity.ActorContext{}, false
	}
	return saved.actor, true
}

// resolveGameplayActor reuses the actor UndeliveredReplay already resolved for
// this request's bearer, so a state MID authenticates once per request.
func resolveGameplayActor(ctx context.Context, authority apprealtime.GameplayAuthorityPort, bearer string, now time.Time) (identity.ActorContext, error) {
	if actor, ok := resolvedActorFor(ctx, bearer); ok {
		return actor, nil
	}
	return authority.ResolveGameplayBearer(ctx, bearer, now)
}
