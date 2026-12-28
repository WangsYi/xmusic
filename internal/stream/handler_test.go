package stream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/repo/sqlite"
	"xmusic/internal/source"
)

type stubAudioProvider struct {
	streamURL string
	calls     atomic.Int32
}

func (p *stubAudioProvider) ID() string                          { return "stub" }
func (p *stubAudioProvider) Name() string                        { return "Stub" }
func (p *stubAudioProvider) Capabilities() source.Capability     { return source.CapStream }
func (p *stubAudioProvider) Search(ctx context.Context, req source.SearchRequest) (*source.SearchResult, error) {
	return &source.SearchResult{}, nil
}
func (p *stubAudioProvider) ResolveItem(ctx context.Context, ref source.SourceRef) (*source.MediaItem, error) {
	return &source.MediaItem{SourceID: "stub", ExternalID: ref.ExternalID}, nil
}
func (p *stubAudioProvider) ResolveCollection(ctx context.Context, ref source.SourceRef) (*source.CollectionBundle, error) {
	return &source.CollectionBundle{SourceID: "stub", ExternalID: ref.ExternalID}, nil
}
func (p *stubAudioProvider) GetTimelineEvidence(ctx context.Context, ref source.SourceRef) (*source.TimelineEvidence, error) {
	return &source.TimelineEvidence{}, nil
}
func (p *stubAudioProvider) GetStreamInfo(ctx context.Context, ref source.SourceRef, opt source.StreamOption) (*source.StreamInfo, error) {
	p.calls.Add(1)
	return &source.StreamInfo{
		URL:    p.streamURL,
		Format: "m4a",
	}, nil
}

func TestServeTrackStream_HeadAndStreamInfoCache(t *testing.T) {
	audioPayload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", "36")
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Header.Get("Range") == "bytes=0-3" {
			w.Header().Set("Content-Range", "bytes 0-3/36")
			w.Header().Set("Content-Length", "4")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(audioPayload[:4])
			return
		}
		w.Header().Set("Content-Length", "36")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(audioPayload)
	}))
	defer upstream.Close()

	st, err := sqlite.Open(filepath.Join(t.TempDir(), "stream.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	col := &domain.Collection{ID: "col1", SourceID: "stub", ExternalID: "e1", Title: "C1"}
	if err := st.UpsertCollection(ctx, col); err != nil {
		t.Fatal(err)
	}
	asset := &domain.MediaAsset{ID: "ast1", CollectionID: "col1", SourceID: "stub", ExternalID: "e1", SubID: "s1", Title: "T1", CacheTier: "none"}
	if err := st.UpsertMediaAsset(ctx, asset); err != nil {
		t.Fatal(err)
	}
	track := &domain.Track{ID: "trk1", AssetID: "ast1", CollectionID: "col1", TrackNo: 1, Title: "T1", Artist: "A1", DurationMS: 10000, SliceCacheTier: "none"}
	if err := st.UpsertTrack(ctx, track); err != nil {
		t.Fatal(err)
	}
	src := &domain.TrackSource{ID: "ts1", TrackID: "trk1", SourceID: "stub", ExternalID: "e1", SubID: "s1", Priority: 1, HealthScore: 100}
	if err := st.UpsertTrackSource(ctx, src); err != nil {
		t.Fatal(err)
	}

	prov := &stubAudioProvider{streamURL: upstream.URL}
	reg := source.NewRegistry()
	reg.Register(prov)

	h := NewHandler(st, reg, nil)

	// 1. HEAD probe returns 200 + Content-Length + Accept-Ranges + empty body
	headReq := httptest.NewRequest(http.MethodHead, "/api/v1/stream/trk1", nil)
	headRec := httptest.NewRecorder()
	h.ServeTrackStream(headRec, headReq, "trk1")
	if headRec.Code != http.StatusOK {
		t.Fatalf("HEAD expected 200, got %d", headRec.Code)
	}
	if headRec.Header().Get("Content-Length") != "36" {
		t.Fatalf("HEAD expected Content-Length=36, got %q", headRec.Header().Get("Content-Length"))
	}
	if headRec.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("HEAD expected Accept-Ranges=bytes, got %q", headRec.Header().Get("Accept-Ranges"))
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("HEAD expected empty body, got %d bytes", headRec.Body.Len())
	}

	// 2. Subsequent Range GET hits short-TTL StreamInfo cache (provider called only ONCE)
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/stream/trk1", nil)
	getReq.Header.Set("Range", "bytes=0-3")
	getRec := httptest.NewRecorder()
	h.ServeTrackStream(getRec, getReq, "trk1")
	if getRec.Code != http.StatusPartialContent || getRec.Body.String() != "0123" {
		t.Fatalf("Range GET unexpected: code=%d body=%q", getRec.Code, getRec.Body.String())
	}
	if got := prov.calls.Load(); got != 1 {
		t.Fatalf("expected GetStreamInfo to be called once due to TTL cache, got %d", got)
	}

	// 3. Cache expiration forces re-resolve
	h.streamCacheMu.Lock()
	e := h.streamCache["trk1"]
	e.expiresAt = time.Now().Add(-time.Second)
	h.streamCache["trk1"] = e
	h.streamCacheMu.Unlock()

	headReq2 := httptest.NewRequest(http.MethodHead, "/api/v1/stream/trk1", nil)
	headRec2 := httptest.NewRecorder()
	h.ServeTrackStream(headRec2, headReq2, "trk1")
	if got := prov.calls.Load(); got != 2 {
		t.Fatalf("expected GetStreamInfo re-resolve after TTL expiry, got %d", got)
	}

	// 4. Upstream returning 404 to HEAD must fall back to Range: bytes=0-0 GET
	upstream404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Type", "audio/mp4")
			w.Header().Set("Content-Range", "bytes 0-0/7820674")
			w.Header().Set("Content-Length", "1")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte{0})
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream404.Close()

	prov.streamURL = upstream404.URL
	h.invalidateCachedStreamInfo("trk1")
	headReq3 := httptest.NewRequest(http.MethodHead, "/api/v1/stream/trk1", nil)
	headRec3 := httptest.NewRecorder()
	h.ServeTrackStream(headRec3, headReq3, "trk1")
	if headRec3.Code != http.StatusOK || headRec3.Header().Get("Content-Length") != "7820674" || headRec3.Header().Get("X-XMusic-Cache") != "miss-head" {
		t.Fatalf("expected HEAD 404 fallback to return 200 CL=7820674 X-XMusic-Cache=miss-head, got code=%d cl=%q hdr=%q", headRec3.Code, headRec3.Header().Get("Content-Length"), headRec3.Header().Get("X-XMusic-Cache"))
	}
}

func TestServeTrackStream_TransparentMidStreamResume(t *testing.T) {
	fullPayload := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz")
	var reqCount atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := reqCount.Add(1)
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("Accept-Ranges", "bytes")
		if n == 1 {
			// Simulate Bilibili CDN dropping TCP connection halfway after promising full Content-Length!
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", 500)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = rw.WriteString("HTTP/1.1 200 OK\r\nContent-Type: audio/mp4\r\nContent-Length: 62\r\nAccept-Ranges: bytes\r\n\r\n")
			_, _ = rw.Write(fullPayload[:20])
			_ = rw.Flush()
			return
		}
		if r.Header.Get("Range") == "bytes=20-61" {
			w.Header().Set("Content-Range", "bytes 20-61/62")
			w.Header().Set("Content-Length", "42")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(fullPayload[20:])
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer upstream.Close()

	st, err := sqlite.Open(filepath.Join(t.TempDir(), "resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	_ = st.UpsertCollection(ctx, &domain.Collection{ID: "c1", SourceID: "stub", ExternalID: "e1", Title: "C1"})
	_ = st.UpsertMediaAsset(ctx, &domain.MediaAsset{ID: "a1", CollectionID: "c1", SourceID: "stub", ExternalID: "e1", SubID: "s1", Title: "T1", CacheTier: "none"})
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t1", AssetID: "a1", CollectionID: "c1", TrackNo: 1, Title: "T1", Artist: "A1", DurationMS: 10000, SliceCacheTier: "none"})
	_ = st.UpsertTrackSource(ctx, &domain.TrackSource{ID: "ts1", TrackID: "t1", SourceID: "stub", ExternalID: "e1", SubID: "s1", Priority: 1, HealthScore: 100})

	prov := &stubAudioProvider{streamURL: upstream.URL}
	reg := source.NewRegistry()
	reg.Register(prov)
	h := NewHandler(st, reg, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/stream/t1?live=1", nil)
	rec := httptest.NewRecorder()
	h.ServeTrackStream(rec, req, "t1")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Body.String() != string(fullPayload) {
		t.Fatalf("expected seamlessly resumed full payload (%d B), got %q (%d B)", len(fullPayload), rec.Body.String(), rec.Body.Len())
	}
	if reqCount.Load() != 2 {
		t.Fatalf("expected 2 upstream requests (drop + resume), got %d", reqCount.Load())
	}
}

func TestServeTrackStream_LiveConsistencyNeverMixesCachedAndUpstream(t *testing.T) {
	upstreamPayload := []byte("UPSTREAM_RAW_BYTES_0123456789abcdefghijklmnopqrstuvwxyz")
	localPayload := []byte("REMUXED_LOCAL_FILE_9876543210zyxwvutsrqponmlkjihgfedcba")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Header.Get("Range") == "bytes=10-19" {
			w.Header().Set("Content-Range", "bytes 10-19/55")
			w.Header().Set("Content-Length", "10")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(upstreamPayload[10:20])
			return
		}
		w.Header().Set("Content-Length", "55")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(upstreamPayload)
	}))
	defer upstream.Close()

	dir := t.TempDir()
	st, err := sqlite.Open(filepath.Join(dir, "mix.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	localFile := filepath.Join(dir, "cached.m4a")
	if err := os.WriteFile(localFile, localPayload, 0o644); err != nil {
		t.Fatal(err)
	}

	_ = st.UpsertCollection(ctx, &domain.Collection{ID: "c1", SourceID: "stub", ExternalID: "e1", Title: "C1"})
	_ = st.UpsertMediaAsset(ctx, &domain.MediaAsset{ID: "a1", CollectionID: "c1", SourceID: "stub", ExternalID: "e1", SubID: "s1", Title: "T1", CacheTier: "l2", CachePath: localFile})
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t_cached", AssetID: "a1", CollectionID: "c1", TrackNo: 1, Title: "FIND YOU", Artist: "GEM", DurationMS: 10000, SliceCacheTier: "l2", SliceCachePath: localFile})
	_ = st.UpsertTrackSource(ctx, &domain.TrackSource{ID: "ts1", TrackID: "t_cached", SourceID: "stub", ExternalID: "e1", SubID: "s1", Priority: 1, HealthScore: 100})

	prov := &stubAudioProvider{streamURL: upstream.URL}
	reg := source.NewRegistry()
	reg.Register(prov)
	h := NewHandler(st, reg, nil)

	// Case 1 (FIND YOU bug): already cached before play -> ?live=1 Range 0-9 AND Range 10-19 MUST BOTH serve localFile!
	r1 := httptest.NewRequest(http.MethodGet, "/api/v1/stream/t_cached?live=1", nil)
	r1.Header.Set("Range", "bytes=0-9")
	w1 := httptest.NewRecorder()
	h.ServeTrackStream(w1, r1, "t_cached")
	if w1.Header().Get("X-XMusic-Cache") != "hit-slice" || w1.Body.String() != string(localPayload[:10]) {
		t.Fatalf("case 1 req1 failed: hdr=%q body=%q", w1.Header().Get("X-XMusic-Cache"), w1.Body.String())
	}

	r2 := httptest.NewRequest(http.MethodGet, "/api/v1/stream/t_cached?live=1", nil)
	r2.Header.Set("Range", "bytes=10-19")
	w2 := httptest.NewRecorder()
	h.ServeTrackStream(w2, r2, "t_cached")
	if w2.Header().Get("X-XMusic-Cache") != "hit-slice" || w2.Body.String() != string(localPayload[10:20]) {
		t.Fatalf("case 1 req2 MUST stay on hit-slice (never mix upstream!), got hdr=%q body=%q", w2.Header().Get("X-XMusic-Cache"), w2.Body.String())
	}

	// Case 2: uncached at start -> req1 hits miss-proxy, cache completes mid-song -> req2 non-zero Range stays on miss-proxy!
	_ = st.UpsertMediaAsset(ctx, &domain.MediaAsset{ID: "a2", CollectionID: "c1", SourceID: "stub", ExternalID: "e2", SubID: "s2", Title: "T2", CacheTier: "none"})
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t_live", AssetID: "a2", CollectionID: "c1", TrackNo: 2, Title: "Live", Artist: "A", DurationMS: 10000, SliceCacheTier: "none"})
	_ = st.UpsertTrackSource(ctx, &domain.TrackSource{ID: "ts2", TrackID: "t_live", SourceID: "stub", ExternalID: "e2", SubID: "s2", Priority: 1, HealthScore: 100})

	r3 := httptest.NewRequest(http.MethodGet, "/api/v1/stream/t_live?live=1", nil)
	w3 := httptest.NewRecorder()
	h.ServeTrackStream(w3, r3, "t_live")
	if w3.Header().Get("X-XMusic-Cache") != "miss-proxy" {
		t.Fatalf("case 2 req1 expected miss-proxy, got %q", w3.Header().Get("X-XMusic-Cache"))
	}
	// Simulate L2 cache finishing mid-song
	_ = st.UpdateTrackSliceCache(ctx, "t_live", "l2", localFile, int64(len(localPayload)))
	r4 := httptest.NewRequest(http.MethodGet, "/api/v1/stream/t_live?live=1", nil)
	r4.Header.Set("Range", "bytes=10-19")
	w4 := httptest.NewRecorder()
	h.ServeTrackStream(w4, r4, "t_live")
	if w4.Header().Get("X-XMusic-Cache") != "miss-proxy" || w4.Body.String() != string(upstreamPayload[10:20]) {
		t.Fatalf("case 2 req2 expected sticky miss-proxy, got hdr=%q body=%q", w4.Header().Get("X-XMusic-Cache"), w4.Body.String())
	}
}
