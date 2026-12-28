package jsplugin

import (
	"context"
	"net/http"
)

func newGetRequest(ctx context.Context, rawURL string) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
}
