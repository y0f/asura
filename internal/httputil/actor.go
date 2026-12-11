package httputil

import (
	"context"

	"github.com/y0f/asura/v4/internal/app"
)

// Actor returns the authenticated identity of a request.
func Actor(ctx context.Context) app.Actor {
	return app.Actor{Key: GetAPIKey(ctx)}
}
