//go:build !xmusic_ext

package ext

import "context"

// Bootstrap initializes user-configured extension settings without any built-in
// third-party platform adapters.
func Bootstrap(ctx context.Context, deps BootstrapDeps) (*BootstrapResult, error) {
	LoadConfig(ctx, deps.Store)
	return &BootstrapResult{}, nil
}
