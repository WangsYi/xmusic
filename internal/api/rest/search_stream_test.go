package rest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xmusic/internal/config"
	"xmusic/internal/domain"
	"xmusic/internal/repo/sqlite"
	"xmusic/internal/source"
)

type stubSearchProvider struct {
	id           string
	name         string
	delay        time.Duration
	items        []source.SearchItem
	page2Items   []source.SearchItem
	hasMore      bool
	lastPageSize int
	err          error
}

func (p *stubSearchProvider) ID() string   { return p.id }
func (p *stubSearchProvider) Name() string { return p.name }
func (p *stubSearchProvider) Capabilities() source.Capability {
	return source.CapSearch | source.CapStream
}
func (p *stubSearchProvider) Search(ctx context.Context, req source.SearchRequest) (*source.SearchResult, error) {
	p.lastPageSize = req.PageSize
	if p.delay > 0 {
		select {
		case <-time.After(p.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	if req.Page == 2 && p.page2Items != nil {
		return &source.SearchResult{Items: p.page2Items, Page: 2, HasMore: false}, nil
	}
	return &source.SearchResult{Items: p.items, Page: req.Page, HasMore: p.hasMore}, nil
}
func (p *stubSearchProvider) ResolveItem(context.Context, source.SourceRef) (*source.MediaItem, error) {
	return nil, nil
}
func (p *stubSearchProvider) ResolveCollection(context.Context, source.SourceRef) (*source.CollectionBundle, error) {
	return nil, nil
}
func (p *stubSearchProvider) GetTimelineEvidence(context.Context, source.SourceRef) (*source.TimelineEvidence, error) {
	return nil, nil
}
func (p *stubSearchProvider) GetStreamInfo(context.Context, source.SourceRef, source.StreamOption) (*source.StreamInfo, error) {
	return nil, nil
}

type sseEvent struct {
	event string
	data  string
}

func parseSSEEvents(body string) []sseEvent {
	blocks := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n")
	out := make([]sseEvent, 0)
	for _, blk := range blocks {
		blk = strings.TrimSpace(blk)
		if blk == "" {
			continue
		}
		var ev sseEvent
		for _, line := range strings.Split(blk, "\n") {
			if strings.HasPrefix(line, "event:") {
				ev.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				ev.data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		}
		if ev.event != "" {
			out = append(out, ev)
		}
	}
	return out
}

func TestSearchStream_OrderNoGzipAndSourceErrorIsolation(t *testing.T) {
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "sse.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()

	cfg := config.Default()
	cfg.SecretKey = []byte("0123456789abcdef0123456789abcdef")

	// Seed 1 cached local track and 1 non-cached local track matching "晴天".
	col := &domain.Collection{SourceID: "bilibili", ExternalID: "BVSSE", Kind: "single", Title: "SSECol"}
	_ = st.UpsertCollection(ctx, col)
	assetCached := &domain.MediaAsset{CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVSSE", SubID: "1", Title: "晴天", DurationMS: 269000, CacheTier: "l2"}
	assetUncached := &domain.MediaAsset{CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVSSE2", SubID: "1", Title: "晴天Live", DurationMS: 270000}
	_ = st.UpsertMediaAsset(ctx, assetCached)
	_ = st.UpsertMediaAsset(ctx, assetUncached)
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t-cached", AssetID: assetCached.ID, CollectionID: col.ID, Title: "晴天", Artist: "周杰伦", DurationMS: 269000})
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t-uncached", AssetID: assetUncached.ID, CollectionID: col.ID, Title: "晴天 Live", Artist: "周杰伦", DurationMS: 270000})

	ytStub := &stubSearchProvider{
		id:         "youtube",
		name:       "YouTube",
		delay:      10 * time.Millisecond,
		hasMore:    true,
		items:      []source.SearchItem{{SourceID: "youtube", ExternalID: "DYptgVvkVLQ", Title: "晴天", Author: "Jay Chou"}},
		page2Items: []source.SearchItem{{SourceID: "youtube", ExternalID: "PAGE2ITEM", Title: "晴天 Page2", Author: "Jay Chou"}},
	}
	reg := source.NewRegistry()
	reg.Register(ytStub)
	reg.Register(&stubSearchProvider{
		id:    "broken_src",
		name:  "Broken",
		delay: 5 * time.Millisecond,
		err:   errors.New("upstream boom"),
	})

	srv := NewServer(cfg, st, reg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := srv.Handler()

	// Request WITH Accept-Encoding: gzip must STILL skip gzip for SSE!
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search/stream?q=%E6%99%B4%E5%A4%A9&limit=10", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	if shouldGzipRequest(req) {
		t.Fatal("expected shouldGzipRequest=false for /api/v1/search/stream")
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("expected NO Content-Encoding on SSE stream, got %q", rec.Header().Get("Content-Encoding"))
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("expected text/event-stream Content-Type, got %q", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("expected X-Accel-Buffering: no")
	}

	events := parseSSEEvents(rec.Body.String())
	if len(events) != 5 {
		t.Fatalf("expected 5 SSE events (start, local, source, source_error, done), got %d: %+v", len(events), events)
	}
	if events[0].event != "start" || events[1].event != "local" || events[len(events)-1].event != "done" {
		t.Fatalf("unexpected SSE event sequence: %+v", events)
	}

	var localPayload struct {
		CachedTracks  []domain.TrackView `json:"cached_tracks"`
		LibraryTracks []domain.TrackView `json:"library_tracks"`
	}
	if err := json.Unmarshal([]byte(events[1].data), &localPayload); err != nil {
		t.Fatal(err)
	}
	if len(localPayload.CachedTracks) != 1 || localPayload.CachedTracks[0].ID != "t-cached" {
		t.Fatalf("expected t-cached in cached_tracks, got %+v", localPayload.CachedTracks)
	}
	if len(localPayload.LibraryTracks) != 1 || localPayload.LibraryTracks[0].ID != "t-uncached" {
		t.Fatalf("expected t-uncached in library_tracks, got %+v", localPayload.LibraryTracks)
	}

	seenSource, seenErr := false, false
	for _, ev := range events[2:4] {
		if ev.event == "source" && strings.Contains(ev.data, "DYptgVvkVLQ") {
			var srcPayload struct {
				SourceID string `json:"source_id"`
				Page     int    `json:"page"`
				HasMore  bool   `json:"has_more"`
			}
			if err := json.Unmarshal([]byte(ev.data), &srcPayload); err != nil {
				t.Fatal(err)
			}
			if srcPayload.Page != 1 || !srcPayload.HasMore {
				t.Fatalf("expected page=1 and has_more=true in SSE source event, got %+v", srcPayload)
			}
			seenSource = true
		}
		if ev.event == "source_error" && strings.Contains(ev.data, "upstream boom") {
			seenErr = true
		}
	}
	if !seenSource || !seenErr {
		t.Fatalf("expected both source and source_error events, got %+v", events)
	}
	if ytStub.lastPageSize != 20 {
		t.Fatalf("expected handleSearchStream to request PageSize=20, got %d", ytStub.lastPageSize)
	}

	// Verify /api/v1/sources/search returns page 2 cleanly.
	p2Req := httptest.NewRequest(http.MethodGet, "/api/v1/sources/search?source=youtube&q=%E6%99%B4%E5%A4%A9&page=2&page_size=20", nil)
	p2Rec := httptest.NewRecorder()
	h.ServeHTTP(p2Rec, p2Req)
	if p2Rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on page 2 search, got %d body=%s", p2Rec.Code, p2Rec.Body.String())
	}
	var p2Resp source.SearchResult
	if err := json.Unmarshal(p2Rec.Body.Bytes(), &p2Resp); err != nil {
		t.Fatal(err)
	}
	if p2Resp.Page != 2 || p2Resp.HasMore || len(p2Resp.Items) != 1 || p2Resp.Items[0].ExternalID != "PAGE2ITEM" {
		t.Fatalf("unexpected page 2 response: %+v", p2Resp)
	}
}
