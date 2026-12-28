package rest

import (
	"net/http"
	"strconv"
	"strings"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
)

func (s *Server) handleLibraryFacets(w http.ResponseWriter, r *http.Request) {
	userID := s.readUserID(r)
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	facets, err := s.store.GetLibraryFacets(r.Context(), userID, scope)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, facets)
}

func (s *Server) handleLibraryBrowse(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	userID := s.readUserID(r)
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}

	items, total, err := s.store.BrowseLibrary(r.Context(), repo.LibraryBrowseFilter{
		UserID:       userID,
		Scope:        strings.TrimSpace(q.Get("scope")),
		Filter:       strings.TrimSpace(q.Get("filter")),
		Artist:       strings.TrimSpace(q.Get("artist")),
		ArtistPrefix: strings.TrimSpace(q.Get("artist_prefix")),
		Language:     strings.TrimSpace(q.Get("language")),
		Genre:        strings.TrimSpace(q.Get("genre")),
		Mood:         strings.TrimSpace(q.Get("mood")),
		Scene:        strings.TrimSpace(q.Get("scene")),
		Era:          strings.TrimSpace(q.Get("era")),
		Tag:          strings.TrimSpace(q.Get("tag")),
		CollectionID: strings.TrimSpace(q.Get("collection_id")),
		Query:        strings.TrimSpace(q.Get("q")),
		Sort:         strings.TrimSpace(q.Get("sort")),
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = make([]domain.TrackView, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":    items,
		"total":    total,
		"has_more": offset+len(items) < total,
	})
}
