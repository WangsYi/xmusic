package ext

import (
	"context"
	"net/http"

	"xmusic/internal/config"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

// AuthAccountStatus summarizes an optional built-in source account for native UI settings.
type AuthAccountStatus struct {
	Available        bool   `json:"available"`
	LoggedIn         bool   `json:"logged_in"`
	Username         string `json:"username"`
	MID              int64  `json:"mid"`
	VIPLabel         string `json:"vip_label"`
	CircuitOpen      bool   `json:"circuit_open"`
	RemainingSec     int64  `json:"remaining_sec"`
	LastRiskCode     int    `json:"last_risk_code"`
	LastRiskMsg      string `json:"last_risk_msg"`
	RequestsLastHour int    `json:"requests_last_hour"`
}

// PrimarySourceAuth exposes optional login/cookie/guard management for a compiled-in source.
type PrimarySourceAuth interface {
	Status(ctx context.Context) AuthAccountStatus
	SaveCookie(ctx context.Context, userID, sessData, csrf, uid string) error
	Logout(ctx context.Context) error
	ResetGuard()
}

// RouteMountDeps supplies core helpers to extension-registered HTTP routes.
type RouteMountDeps struct {
	Mux          *http.ServeMux
	RequireAdmin func(http.HandlerFunc) http.HandlerFunc
	CurrentUser  func(http.ResponseWriter, *http.Request) string
	WriteJSON    func(http.ResponseWriter, int, any)
	WriteError   func(http.ResponseWriter, int, string)
	WriteUpErr   func(http.ResponseWriter, int, error)
}

// BootstrapDeps supplies core runtime objects to extension initialization.
type BootstrapDeps struct {
	ConfigPath string
	Config     *config.Config
	Store      repo.Store
	Registry   *source.Registry
}

// BootstrapResult contains optional adapters created by the compiled-in extension bundle.
type BootstrapResult struct {
	Guard       SourceGuard
	PrimaryAuth PrimarySourceAuth
	MountRoutes func(deps RouteMountDeps)
}
