package rest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/library"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
)

const (
	sessionCookieName = "xmusic_session"
	guestIDHeaderName = "X-XMusic-Guest-ID"
	pbkdf2Iterations  = 120000
	sessionMaxAgeSec  = 31536000
)

var validUsernameRe = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,32}$`)

type authUserDTO struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	IsGuest  bool   `json:"is_guest"`
}

func toAuthUserDTO(u *domain.User) authUserDTO {
	if u == nil {
		return authUserDTO{}
	}
	return authUserDTO{
		ID:       u.ID,
		Username: u.Username,
		Role:     u.Role,
		IsGuest:  u.IsGuest,
	}
}

func (s *Server) registerAuthRoutes() {
	s.mux.HandleFunc("GET /api/v1/auth/me", s.handleAuthMe)
	s.mux.HandleFunc("POST /api/v1/auth/register", s.handleAuthRegister)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.handleAuthLogout)
}

func (s *Server) sessionSecret() []byte {
	if s.cfg != nil && len(s.cfg.SecretKey) >= 16 {
		return s.cfg.SecretKey
	}
	return []byte("xmusic-default-ephemeral-session-key")
}

func (s *Server) signSessionToken(userID string) string {
	idEnc := base64.RawURLEncoding.EncodeToString([]byte(userID))
	mac := hmac.New(sha256.New, s.sessionSecret())
	_, _ = mac.Write([]byte("xmusic-session-v1:" + userID))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return idEnc + "." + sig
}

func (s *Server) verifySessionToken(token string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	idBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || len(idBytes) == 0 {
		return "", false
	}
	userID := string(idBytes)
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, s.sessionSecret())
	_, _ = mac.Write([]byte("xmusic-session-v1:" + userID))
	expected := mac.Sum(nil)
	if !hmac.Equal(sigBytes, expected) {
		return "", false
	}
	return userID, true
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, userID string) {
	secure := r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.signSessionToken(userID),
		Path:     "/",
		MaxAge:   sessionMaxAgeSec,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

func isLoopbackRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" ||
		strings.TrimSpace(r.Header.Get("X-Real-IP")) != "" ||
		strings.TrimSpace(r.Header.Get("Forwarded")) != "" {
		return false
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) resolveLocalAdmin(r *http.Request) *domain.User {
	if !s.autoLocalAdmin || s.store == nil || !isLoopbackRequest(r) {
		return nil
	}
	u, err := s.store.GetUserByID(r.Context(), repo.DefaultUserID)
	if err == nil && u != nil && u.Enabled && u.Role == "admin" {
		return u
	}
	return nil
}

func (s *Server) resolveExistingUser(r *http.Request) *domain.User {
	if s.store == nil {
		return nil
	}
	if ck, err := r.Cookie(sessionCookieName); err == nil && ck.Value != "" {
		if userID, ok := s.verifySessionToken(ck.Value); ok {
			if u, err := s.store.GetUserByID(r.Context(), userID); err == nil && u.Enabled {
				return u
			}
		}
	}
	if u := s.resolveLocalAdmin(r); u != nil {
		return u
	}
	// Fallback header allowed strictly for pre-existing enabled guest rows.
	if guestID := strings.TrimSpace(r.Header.Get(guestIDHeaderName)); guestID != "" {
		if u, err := s.store.GetUserByID(r.Context(), guestID); err == nil && u.Enabled && u.IsGuest && u.Role == "guest" {
			return u
		}
	}
	return nil
}

func (s *Server) createGuestUser(w http.ResponseWriter, r *http.Request) (*domain.User, error) {
	uid := pkg.NewID()
	short := uid
	if len(short) > 10 {
		short = short[len(short)-10:]
	}
	u := &domain.User{
		ID:       "guest_" + uid,
		Username: "guest_" + strings.ToLower(short),
		Role:     "guest",
		IsGuest:  true,
		Enabled:  true,
	}
	if err := s.store.CreateUser(r.Context(), u); err != nil {
		return nil, err
	}
	s.setSessionCookie(w, r, u.ID)
	return u, nil
}

func (s *Server) resolveOrCreateUser(w http.ResponseWriter, r *http.Request) (*domain.User, error) {
	if u := s.resolveExistingUser(r); u != nil {
		return u, nil
	}
	return s.createGuestUser(w, r)
}

func (s *Server) currentUserID(w http.ResponseWriter, r *http.Request) string {
	u, err := s.resolveOrCreateUser(w, r)
	if err != nil || u == nil {
		return repo.DefaultUserID
	}
	return u.ID
}

// readUserID resolves an existing session/guest user ID without creating a new
// guest row in SQLite for stateless/bot/crawler read-only GET requests.
func (s *Server) readUserID(r *http.Request) string {
	if u := s.resolveExistingUser(r); u != nil {
		return u.ID
	}
	return "anon"
}

// requireAdmin returns 403 Forbidden unless the caller holds a valid signed admin session.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.resolveExistingUser(r)
		if u == nil || u.Role != "admin" {
			writeError(w, http.StatusForbidden, "admin access required")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	u, err := s.resolveOrCreateUser(w, r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": toAuthUserDTO(u)})
}

func (s *Server) handleAuthRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	username := strings.TrimSpace(body.Username)
	if !validUsernameRe.MatchString(username) {
		writeError(w, http.StatusBadRequest, "用户名须为 3-32 位字母、数字或 . _ -")
		return
	}
	if len(body.Password) < 6 {
		writeError(w, http.StatusBadRequest, "密码长度至少需要 6 位")
		return
	}
	if _, err := s.store.GetUserByUsername(r.Context(), username); err == nil {
		writeError(w, http.StatusConflict, "用户名已被占用")
		return
	}

	pwHash, err := hashPasswordPBKDF2(body.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hash password failed")
		return
	}

	existing := s.resolveExistingUser(r)
	if existing != nil && existing.IsGuest {
		if err := s.store.UpgradeGuestUser(r.Context(), existing.ID, username, pwHash, body.Password); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				writeError(w, http.StatusConflict, "用户名已被占用")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		upgraded, err := s.store.GetUserByID(r.Context(), existing.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.setSessionCookie(w, r, upgraded.ID)
		writeJSON(w, http.StatusOK, map[string]any{"user": toAuthUserDTO(upgraded)})
		return
	}

	u := &domain.User{
		Username:         username,
		PasswordHash:     pwHash,
		SubsonicPassword: body.Password,
		Role:             "user",
		IsGuest:          false,
		Enabled:          true,
	}
	if err := s.store.CreateUser(r.Context(), u); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "用户名已被占用")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.setSessionCookie(w, r, u.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"user": toAuthUserDTO(u)})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		MergeGuest *bool  `json:"merge_guest"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	username := strings.TrimSpace(body.Username)
	if username == "" || body.Password == "" {
		writeError(w, http.StatusBadRequest, "请输入用户名和密码")
		return
	}
	target, err := s.store.GetUserByUsername(r.Context(), username)
	if err != nil || !target.Enabled || target.IsGuest {
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	if !verifyUserPassword(target, body.Password) {
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}

	mergeGuest := body.MergeGuest == nil || *body.MergeGuest
	if caller := s.resolveExistingUser(r); caller != nil && caller.IsGuest && caller.ID != target.ID {
		if mergeGuest {
			_ = s.store.MergeGuestUser(r.Context(), caller.ID, target.ID)
		} else {
			// Clean up abandoned temporary guest account when logging into an existing account.
			_ = s.store.DeleteUser(r.Context(), caller.ID)
		}
	}
	s.setSessionCookie(w, r, target.ID)
	writeJSON(w, http.StatusOK, map[string]any{"user": toAuthUserDTO(target)})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if u := s.resolveLocalAdmin(r); u != nil {
		s.setSessionCookie(w, r, u.ID)
		writeJSON(w, http.StatusOK, map[string]any{"user": toAuthUserDTO(u)})
		return
	}
	u, err := s.createGuestUser(w, r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": toAuthUserDTO(u)})
}

// handleSearchPlay is the listener-safe search-to-play endpoint open to guest/user/admin.
func (s *Server) handleSearchPlay(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SourceID   string `json:"source_id"`
		ExternalID string `json:"external_id"`
		Title      string `json:"title"`
		Author     string `json:"author"`
		CoverURL   string `json:"cover_url"`
		DurationMS int64  `json:"duration_ms"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	srcID := strings.TrimSpace(body.SourceID)
	extID := strings.TrimSpace(body.ExternalID)
	if srcID == "" || extID == "" {
		writeError(w, http.StatusBadRequest, "source_id and external_id are required")
		return
	}
	ctx := r.Context()
	userID := s.currentUserID(w, r)

	// Reuse existing indexed track if already present in DB.
	if tv, err := s.store.GetTrackByExternal(ctx, userID, srcID, extID); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"track":  tv,
			"tracks": []domain.TrackView{*tv},
		})
		return
	}

	if ext.IsBuiltinSource(srcID) {
		if s.indexer == nil {
			writeError(w, http.StatusServiceUnavailable, "indexer not configured")
			return
		}
		input := extID
		if norm, ok := ext.NormalizePlayInput(srcID, extID); ok {
			input = norm
		}
		res, err := s.indexer.IndexInput(ctx, input, false)
		if err != nil {
			writeUpstreamError(w, http.StatusBadGateway, err)
			return
		}
		if len(res.Tracks) == 0 {
			writeError(w, http.StatusNotFound, "no playable tracks resolved")
			return
		}
		tracks := make([]domain.TrackView, 0, len(res.Tracks))
		for _, tr := range res.Tracks {
			if tv, gerr := s.store.GetTrackForUser(ctx, userID, tr.ID); gerr == nil {
				tracks = append(tracks, *tv)
			} else {
				tracks = append(tracks, tr)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"track":  tracks[0],
			"tracks": tracks,
		})
		return
	}

	// Fallback for JS plugin sources.
	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = extID
	}
	col := &domain.Collection{
		SourceID:     srcID,
		ExternalID:   "plugin-import:" + srcID,
		Kind:         "single",
		Title:        "自定义音源 · " + srcID,
		UploaderName: srcID,
	}
	if err := s.store.UpsertCollection(ctx, col); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	asset := &domain.MediaAsset{
		CollectionID: col.ID,
		SourceID:     srcID,
		ExternalID:   extID,
		SubID:        "1",
		Title:        title,
		DurationMS:   body.DurationMS,
		CoverURL:     body.CoverURL,
		ParseMethod:  "single",
	}
	if err := s.store.UpsertMediaAsset(ctx, asset); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing, err := s.store.ListTracksByAsset(ctx, asset.ID); err == nil && len(existing) > 0 {
		tv, _ := s.store.GetTrackForUser(ctx, userID, existing[0].ID)
		if tv == nil {
			tv = &existing[0]
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"track":  tv,
			"tracks": []domain.TrackView{*tv},
		})
		return
	}
	trkID := pkg.NewID()
	g, m, sc, lang := library.InferBasicTaxonomy(title, body.Author, col.Title)
	trk := domain.Track{
		ID:           trkID,
		AssetID:      asset.ID,
		CollectionID: col.ID,
		TrackNo:      1,
		Title:        title,
		Artist:       body.Author,
		Album:        col.Title,
		DurationMS:   body.DurationMS,
		StartMS:      0,
		EndMS:        body.DurationMS,
		Genre:        g,
		Mood:         m,
		Scene:        sc,
		Language:     lang,
		CoverURL:     body.CoverURL,
	}
	src := domain.TrackSource{
		TrackID:          trkID,
		SourceID:         srcID,
		ExternalID:       extID,
		SubID:            "1",
		SourceTitle:      title,
		SourceDurationMS: body.DurationMS,
		Priority:         100,
		QualityScore:     100,
		HealthScore:      1.0,
	}
	if _, err := s.store.ReplaceAssetTracks(ctx, asset.ID, []domain.Track{trk}, []domain.TrackSource{src}, false); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tv, err := s.store.GetTrackForUser(ctx, userID, trkID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"track":  tv,
		"tracks": []domain.TrackView{*tv},
	})
}

// Pure-Go RFC 2898 PBKDF2-HMAC-SHA256 (zero CGO, zero external dependencies).
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	hashLen := sha256.Size
	numBlocks := (keyLen + hashLen - 1) / hashLen
	dk := make([]byte, 0, numBlocks*hashLen)
	var blockIdx [4]byte
	for block := 1; block <= numBlocks; block++ {
		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		binary.BigEndian.PutUint32(blockIdx[:], uint32(block))
		mac.Write(blockIdx[:])
		u := mac.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)
		for i := 2; i <= iter; i++ {
			mac.Reset()
			mac.Write(u)
			u = mac.Sum(u[:0])
			for x := range t {
				t[x] ^= u[x]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}

func hashPasswordPBKDF2(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk := pbkdf2SHA256([]byte(password), salt, pbkdf2Iterations, 32)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s",
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

func verifyPasswordPBKDF2(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1000 || iter > 1000000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got := pbkdf2SHA256([]byte(password), salt, iter, len(want))
	return hmac.Equal(got, want)
}

func verifyUserPassword(u *domain.User, password string) bool {
	if u == nil || password == "" {
		return false
	}
	if u.PasswordHash != "" {
		return verifyPasswordPBKDF2(u.PasswordHash, password)
	}
	if u.SubsonicPassword != "" {
		return hmac.Equal([]byte(u.SubsonicPassword), []byte(password))
	}
	return false
}
