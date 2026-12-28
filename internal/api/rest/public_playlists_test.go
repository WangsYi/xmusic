package rest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"xmusic/internal/config"
	"xmusic/internal/domain"
	"xmusic/internal/repo"
	"xmusic/internal/repo/sqlite"
)

func TestPublicCompilationPlaylist_VisibleReadOnlyAndClonable(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "pub_pl.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	col := &domain.Collection{ID: "c1", SourceID: "bilibili", ExternalID: "BVPUB", Kind: "compilation", Title: "热门合集"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{ID: "a1", CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVPUB", SubID: "1", Title: "热门合集", DurationMS: 300000}
	_ = st.UpsertMediaAsset(ctx, asset)
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t1", AssetID: asset.ID, CollectionID: col.ID, Title: "Song 1", Artist: "Artist 1"})
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t2", AssetID: asset.ID, CollectionID: col.ID, Title: "Song 2", Artist: "Artist 2"})

	pubPl := &domain.Playlist{
		UserID:       repo.DefaultUserID,
		Name:         "热门合集",
		Kind:         "normal",
		SourceOrigin: "collection:c1",
	}
	if err := st.CreatePlaylist(ctx, pubPl); err != nil {
		t.Fatal(err)
	}
	_ = st.AddPlaylistTrack(ctx, pubPl.ID, "t1")
	_ = st.AddPlaylistTrack(ctx, pubPl.ID, "t2")

	srv := NewServer(config.Default(), st, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := srv.Handler()

	// Create guest session via /api/v1/playlists request.
	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/playlists", nil)
	recList := httptest.NewRecorder()
	h.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 list playlists, got %d: %s", recList.Code, recList.Body.String())
	}
	cookies := recList.Result().Cookies()

	var listResp struct {
		Playlists []domain.Playlist `json:"playlists"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Playlists) != 2 {
		t.Fatalf("expected 2 playlists (default favorites + public playlist), got %d: %+v", len(listResp.Playlists), listResp.Playlists)
	}
	if listResp.Playlists[0].SourceOrigin != repo.FavoritesPlaylistOrigin || !listResp.Playlists[0].IsOwner || listResp.Playlists[0].IsPublic {
		t.Fatalf("expected guest default favorites playlist at index 0, got %+v", listResp.Playlists[0])
	}
	var got domain.Playlist
	foundPub := false
	for _, pl := range listResp.Playlists {
		if pl.ID == pubPl.ID {
			got = pl
			foundPub = true
			break
		}
	}
	if !foundPub {
		t.Fatalf("expected public playlist %s in list, got %+v", pubPl.ID, listResp.Playlists)
	}
	if !got.IsPublic || got.IsOwner {
		t.Fatalf("expected is_public=true is_owner=false, got is_public=%v is_owner=%v", got.IsPublic, got.IsOwner)
	}

	// Guest can GET detail & tracks.
	reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/playlists/"+pubPl.ID, nil)
	for _, c := range cookies {
		reqGet.AddCookie(c)
	}
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("expected 200 get public playlist, got %d: %s", recGet.Code, recGet.Body.String())
	}

	// Guest cannot DELETE or add track to public playlist.
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/v1/playlists/"+pubPl.ID, nil)
	for _, c := range cookies {
		reqDel.AddCookie(c)
	}
	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusForbidden {
		t.Fatalf("expected 403 delete public playlist by guest, got %d", recDel.Code)
	}

	// Guest can CLONE into own playlist.
	reqClone := httptest.NewRequest(http.MethodPost, "/api/v1/playlists/"+pubPl.ID+"/clone", bytes.NewBufferString("{}"))
	for _, c := range cookies {
		reqClone.AddCookie(c)
	}
	recClone := httptest.NewRecorder()
	h.ServeHTTP(recClone, reqClone)
	if recClone.Code != http.StatusCreated {
		t.Fatalf("expected 201 clone playlist, got %d: %s", recClone.Code, recClone.Body.String())
	}
	var cloneResp struct {
		Playlist     domain.Playlist `json:"playlist"`
		Added        int             `json:"added"`
		AlreadySaved bool            `json:"already_saved"`
	}
	if err := json.Unmarshal(recClone.Body.Bytes(), &cloneResp); err != nil {
		t.Fatal(err)
	}
	if cloneResp.AlreadySaved || cloneResp.Added != 2 || !cloneResp.Playlist.IsOwner || cloneResp.Playlist.IsPublic {
		t.Fatalf("unexpected clone result: %+v", cloneResp)
	}

	// Cloning a second time is idempotent.
	reqClone2 := httptest.NewRequest(http.MethodPost, "/api/v1/playlists/"+pubPl.ID+"/clone", bytes.NewBufferString("{}"))
	for _, c := range cookies {
		reqClone2.AddCookie(c)
	}
	recClone2 := httptest.NewRecorder()
	h.ServeHTTP(recClone2, reqClone2)
	if recClone2.Code != http.StatusOK {
		t.Fatalf("expected 200 idempotent clone, got %d", recClone2.Code)
	}
	var cloneResp2 struct {
		AlreadySaved bool `json:"already_saved"`
	}
	_ = json.Unmarshal(recClone2.Body.Bytes(), &cloneResp2)
	if !cloneResp2.AlreadySaved {
		t.Fatalf("expected already_saved=true on second clone")
	}
}

func TestFavoritesPlaylist_StarSyncDeleteProtectionAndGuestMerge(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "fav_pl.db")
	st, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	col := &domain.Collection{ID: "c1", SourceID: "bilibili", ExternalID: "BVFAV", Kind: "single", Title: "FavCol"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{ID: "a1", CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVFAV", SubID: "1", Title: "FavCol", DurationMS: 200000}
	_ = st.UpsertMediaAsset(ctx, asset)
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t1", AssetID: asset.ID, CollectionID: col.ID, Title: "Fav 1", Artist: "A"})
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t2", AssetID: asset.ID, CollectionID: col.ID, Title: "Fav 2", Artist: "B"})

	// Pre-seed a starred state for default user BEFORE favorites playlist exists (tests backfill).
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO user_track_states(user_id, track_id, is_starred, updated_at) VALUES (?, ?, 1, 1000)`, repo.DefaultUserID, "t1"); err != nil {
		_ = rawDB.Close()
		t.Fatal(err)
	}
	_ = rawDB.Close()

	favDefault, err := st.EnsureFavoritesPlaylist(ctx, repo.DefaultUserID)
	if err != nil || favDefault == nil || favDefault.Name != repo.FavoritesPlaylistName {
		t.Fatalf("EnsureFavoritesPlaylist default failed: err=%v pl=%+v", err, favDefault)
	}
	if favDefault.TrackCount != 1 {
		t.Fatalf("expected backfilled track_count=1 for default favorites, got %d", favDefault.TrackCount)
	}

	srv := NewServer(config.Default(), st, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := srv.Handler()

	// 1. Guest GET /api/v1/playlists auto-creates '喜欢的歌曲' pinned at index 0.
	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/playlists", nil)
	recList := httptest.NewRecorder()
	h.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 list playlists, got %d: %s", recList.Code, recList.Body.String())
	}
	guestCookie := firstCookie(recList, sessionCookieName)
	var listResp struct {
		Playlists []domain.Playlist `json:"playlists"`
	}
	_ = json.Unmarshal(recList.Body.Bytes(), &listResp)
	if len(listResp.Playlists) == 0 || listResp.Playlists[0].SourceOrigin != repo.FavoritesPlaylistOrigin || listResp.Playlists[0].Name != "喜欢的歌曲" {
		t.Fatalf("expected favorites playlist at index 0, got %+v", listResp.Playlists)
	}
	favID := listResp.Playlists[0].ID
	guestID := listResp.Playlists[0].UserID

	// 2. Starring t2 adds it to '喜欢的歌曲'.
	reqStar := httptest.NewRequest(http.MethodPost, "/api/v1/tracks/t2/star", bytes.NewBufferString(`{"starred":true}`))
	reqStar.AddCookie(guestCookie)
	recStar := httptest.NewRecorder()
	h.ServeHTTP(recStar, reqStar)
	if recStar.Code != http.StatusOK {
		t.Fatalf("expected 200 star, got %d: %s", recStar.Code, recStar.Body.String())
	}
	tracks, err := st.ListPlaylistTracksForUser(ctx, guestID, favID)
	if err != nil || len(tracks) != 1 || tracks[0].ID != "t2" {
		t.Fatalf("expected t2 in guest favorites playlist, got err=%v tracks=%+v", err, tracks)
	}

	// 3. DELETE /api/v1/playlists/{favId} must be rejected with 400.
	reqDelPl := httptest.NewRequest(http.MethodDelete, "/api/v1/playlists/"+favID, nil)
	reqDelPl.AddCookie(guestCookie)
	recDelPl := httptest.NewRecorder()
	h.ServeHTTP(recDelPl, reqDelPl)
	if recDelPl.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting favorites playlist, got %d: %s", recDelPl.Code, recDelPl.Body.String())
	}

	// 4. Removing t2 from favorites playlist clears is_starred=false.
	reqRem := httptest.NewRequest(http.MethodDelete, "/api/v1/playlists/"+favID+"/tracks/t2", nil)
	reqRem.AddCookie(guestCookie)
	recRem := httptest.NewRecorder()
	h.ServeHTTP(recRem, reqRem)
	if recRem.Code != http.StatusOK {
		t.Fatalf("expected 200 remove from favorites, got %d: %s", recRem.Code, recRem.Body.String())
	}
	state, err := st.GetTrackState(ctx, guestID, "t2")
	if err != nil || state.IsStarred {
		t.Fatalf("expected is_starred=false after removing from favorites, got err=%v state=%+v", err, state)
	}

	// 5. Re-star t2 for guest, verify unstarring removes from favorites, then re-star & merge into default.
	if err := st.SetTrackStarred(ctx, guestID, "t2", true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTrackStarred(ctx, guestID, "t2", false); err != nil {
		t.Fatal(err)
	}
	tracks, _ = st.ListPlaylistTracksForUser(ctx, guestID, favID)
	if len(tracks) != 0 {
		t.Fatalf("expected 0 tracks after unstarring, got %+v", tracks)
	}
	if err := st.SetTrackStarred(ctx, guestID, "t2", true); err != nil {
		t.Fatal(err)
	}

	// 6. MergeGuestUser merges favorites without creating duplicate '喜欢的歌曲'.
	if err := st.MergeGuestUser(ctx, guestID, repo.DefaultUserID); err != nil {
		t.Fatal(err)
	}
	defaultPls, err := st.ListPlaylists(ctx, repo.DefaultUserID)
	if err != nil {
		t.Fatal(err)
	}
	favCount := 0
	for _, pl := range defaultPls {
		if pl.SourceOrigin == repo.FavoritesPlaylistOrigin {
			favCount++
		}
	}
	if favCount != 1 {
		t.Fatalf("expected exactly 1 favorites playlist after merge, got %d: %+v", favCount, defaultPls)
	}
	mergedTracks, _ := st.ListPlaylistTracksForUser(ctx, repo.DefaultUserID, favDefault.ID)
	if len(mergedTracks) != 2 {
		t.Fatalf("expected 2 merged favorite tracks (t1+t2), got %d: %+v", len(mergedTracks), mergedTracks)
	}
}
