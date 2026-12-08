package httpapi

import (
	"context"

	"exam-notice/internal/config"
)

type ctxKey struct{}

func withKey(ctx context.Context, k config.APIKey) context.Context {
	return context.WithValue(ctx, ctxKey{}, k)
}

func keyFrom(ctx context.Context) config.APIKey {
	if v, ok := ctx.Value(ctxKey{}).(config.APIKey); ok {
		return v
	}
	return config.APIKey{}
}
