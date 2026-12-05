package agent

import (
	"context"

	"github.com/Autumn-27/norma/agentcore"
)

// Configure each run before creating its session. Worker instances are shared,
// so the provider and model options must stay local to the individual run.
func configureSession(ctx context.Context, opts *agentcore.Options) (context.Context, error) {
	if configurer, ok := opts.Provider.(interface {
		ConfigureSession(context.Context, *agentcore.Options) (context.Context, error)
	}); ok {
		return configurer.ConfigureSession(ctx, opts)
	}
	return ctx, nil
}
