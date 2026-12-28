package jsplugin

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/dop251/goja"

	"xmusic/internal/pkg"
	"xmusic/internal/source"
)

var nonIDCharsRe = regexp.MustCompile(`[^a-z0-9_-]+`)

// PluginMetadata holds validated info extracted from a MusicFree-compatible JS plugin.
type PluginMetadata struct {
	ID           string
	Name         string
	Version      string
	Author       string
	Capabilities source.Capability
	RefererRules []source.RefererRule
}

// ExtractorBridge exposes controlled, allowlisted host media-extractor operations
// (no arbitrary shell execution) to explicitly permitted JS plugins.
type ExtractorBridge interface {
	BridgeSearch(ctx context.Context, prefix, query string, count int) (*source.SearchResult, error)
	BridgeResolve(ctx context.Context, rawURL, quality, referer string) (*source.StreamInfo, error)
	BridgeProbe(ctx context.Context, rawURL string, flatPlaylist bool, quality, referer string) (map[string]any, error)
}

var (
	_ source.SourceProvider           = (*Plugin)(nil)
	_ source.LyricProvider            = (*Plugin)(nil)
	_ source.LyricDetailProvider      = (*Plugin)(nil)
	_ source.CoverProvider            = (*Plugin)(nil)
	_ source.ChartsProvider           = (*Plugin)(nil)
	_ source.CatalogProvider          = (*Plugin)(nil)
	_ source.PlaylistImporterProvider = (*Plugin)(nil)
	_ source.InputMatcherProvider     = (*Plugin)(nil)
	_ source.RefererRulesProvider     = (*Plugin)(nil)
)

// Plugin implements source.SourceProvider and source.LyricProvider backed by a sandboxed goja VM.
type Plugin struct {
	meta           PluginMetadata
	code           string
	timeout        time.Duration
	httpClient     *http.Client
	extractor      ExtractorBridge
	allowExtractor bool
}

func (p *Plugin) SetExtractorBridge(bridge ExtractorBridge, allow bool) {
	p.extractor = bridge
	p.allowExtractor = allow
}

func NewPlugin(code string, timeout time.Duration, allowPrivate bool) (*Plugin, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	httpClient := pkg.NewSafeHTTPClient(timeout, allowPrivate)

	p := &Plugin{
		code:       code,
		timeout:    timeout,
		httpClient: httpClient,
	}

	meta, err := p.inspectMetadata(context.Background())
	if err != nil {
		return nil, err
	}
	p.meta = meta
	return p, nil
}

func (p *Plugin) ID() string                         { return p.meta.ID }
func (p *Plugin) Name() string                       { return p.meta.Name }
func (p *Plugin) Version() string                    { return p.meta.Version }
func (p *Plugin) Author() string                     { return p.meta.Author }
func (p *Plugin) Capabilities() source.Capability    { return p.meta.Capabilities }
func (p *Plugin) RefererRules() []source.RefererRule { return append([]source.RefererRule(nil), p.meta.RefererRules...) }

func (p *Plugin) inspectMetadata(ctx context.Context) (PluginMetadata, error) {
	var meta PluginMetadata
	err := p.withVM(ctx, func(vm *goja.Runtime, exports *goja.Object) error {
		platform := strings.TrimSpace(strVal(exports.Get("platform")))
		if platform == "" {
			return fmt.Errorf("plugin must export non-empty platform name")
		}
		meta.Name = platform
		meta.ID = normalizePluginID(platform)
		meta.Version = strings.TrimSpace(strVal(exports.Get("version")))
		if meta.Version == "" {
			meta.Version = "1.0.0"
		}
		meta.Author = strings.TrimSpace(strVal(exports.Get("author")))

		var caps source.Capability
		if isCallable(exports.Get("search")) {
			caps |= source.CapSearch
		}
		if isCallable(exports.Get("getMediaSource")) {
			caps |= source.CapStream
		}
		if isCallable(exports.Get("getLyric")) {
			caps |= source.CapLyrics
		}
		if isCallable(exports.Get("resolveItem")) {
			caps |= source.CapResolveItem
		}
		if isCallable(exports.Get("resolveCollection")) {
			caps |= source.CapResolveCollection
		}
		if isCallable(exports.Get("getTimelineEvidence")) {
			caps |= source.CapTimelineEvidence
		}
		if isCallable(exports.Get("getCover")) {
			caps |= source.CapCover
		}
		if isCallable(exports.Get("getCharts")) && isCallable(exports.Get("getChartTracks")) {
			caps |= source.CapCharts
		}
		if isCallable(exports.Get("getCatalog")) {
			caps |= source.CapCatalog
		}
		if isCallable(exports.Get("importPlaylist")) {
			caps |= source.CapImportPlaylist
		}
		if isCallable(exports.Get("matchInput")) {
			caps |= source.CapMatchInput
		}
		if caps == 0 {
			return fmt.Errorf("plugin must export at least one supported capability function")
		}
		meta.Capabilities = caps

		if rr := exports.Get("refererRules"); rr != nil && !goja.IsUndefined(rr) && !goja.IsNull(rr) {
			if rawList, ok := rr.Export().([]any); ok {
				for _, elem := range rawList {
					m, ok := elem.(map[string]any)
					if !ok {
						continue
					}
					hs := strAny(m["hostSuffix"])
					if hs == "" {
						hs = strAny(m["host_suffix"])
					}
					ref := strAny(m["referer"])
					if hs != "" && (strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://")) {
						meta.RefererRules = append(meta.RefererRules, source.RefererRule{
							HostSuffix: strings.ToLower(strings.TrimPrefix(hs, ".")),
							Referer:    ref,
						})
					}
				}
			}
		}
		return nil
	})
	return meta, err
}

func normalizePluginID(platform string) string {
	low := strings.ToLower(strings.TrimSpace(platform))
	slug := nonIDCharsRe.ReplaceAllString(low, "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		sum := sha256.Sum256([]byte(platform))
		slug = hex.EncodeToString(sum[:4])
	}
	return "js-" + slug
}

func (p *Plugin) withVM(ctx context.Context, fn func(vm *goja.Runtime, exports *goja.Object) error) error {
	return p.withVMTimeout(ctx, 0, fn)
}

func (p *Plugin) withVMTimeout(ctx context.Context, minBulkTimeout time.Duration, fn func(vm *goja.Runtime, exports *goja.Object) error) error {
	vm := goja.New()

	timeout := p.timeout
	if minBulkTimeout > timeout && p.timeout >= time.Second {
		timeout = minBulkTimeout
	}
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem < timeout {
			timeout = rem
		}
	}
	timer := time.AfterFunc(timeout, func() {
		vm.Interrupt("plugin execution timeout")
	})
	defer timer.Stop()

	p.installShims(ctx, vm)

	modObj := vm.NewObject()
	exportsObj := vm.NewObject()
	_ = modObj.Set("exports", exportsObj)
	_ = vm.Set("module", modObj)
	_ = vm.Set("exports", exportsObj)

	if _, err := vm.RunString(p.code); err != nil {
		return fmt.Errorf("plugin load error: %w", err)
	}

	finalExports := modObj.Get("exports")
	if finalExports == nil || goja.IsUndefined(finalExports) || goja.IsNull(finalExports) {
		return fmt.Errorf("plugin module.exports is empty")
	}
	obj := finalExports.ToObject(vm)
	return fn(vm, obj)
}

func (p *Plugin) installShims(ctx context.Context, vm *goja.Runtime) {
	// console.log shim
	console := vm.NewObject()
	_ = console.Set("log", func(call goja.FunctionCall) goja.Value {
		parts := make([]any, 0, len(call.Arguments))
		for _, a := range call.Arguments {
			parts = append(parts, a.Export())
		}
		slog.Debug("jsplugin console", "plugin", p.meta.Name, "args", parts)
		return goja.Undefined()
	})
	_ = console.Set("error", console.Get("log"))
	_ = console.Set("warn", console.Get("log"))
	_ = vm.Set("console", console)

	// btoa / atob
	_ = vm.Set("btoa", func(s string) string {
		return base64.StdEncoding.EncodeToString([]byte(s))
	})
	_ = vm.Set("atob", func(s string) string {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return string(b)
	})

	// axios shim backed by SSRF-safe HTTP client
	axiosObj := vm.NewObject()
	doRequest := func(method, rawURL string, opts map[string]any, bodyData any) goja.Value {
		return vm.ToValue(p.axiosRequest(ctx, vm, method, rawURL, opts, bodyData))
	}
	_ = axiosObj.Set("get", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			panic(vm.NewTypeError("axios.get requires url"))
		}
		rawURL := call.Argument(0).String()
		var opts map[string]any
		if len(call.Arguments) > 1 && !goja.IsUndefined(call.Argument(1)) {
			if m, ok := call.Argument(1).Export().(map[string]any); ok {
				opts = m
			}
		}
		return doRequest(http.MethodGet, rawURL, opts, nil)
	})
	_ = axiosObj.Set("post", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			panic(vm.NewTypeError("axios.post requires url"))
		}
		rawURL := call.Argument(0).String()
		var data any
		if len(call.Arguments) > 1 {
			data = call.Argument(1).Export()
		}
		var opts map[string]any
		if len(call.Arguments) > 2 && !goja.IsUndefined(call.Argument(2)) {
			if m, ok := call.Argument(2).Export().(map[string]any); ok {
				opts = m
			}
		}
		return doRequest(http.MethodPost, rawURL, opts, data)
	})
	_ = axiosObj.Set("request", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			panic(vm.NewTypeError("axios.request requires config"))
		}
		cfg, _ := call.Argument(0).Export().(map[string]any)
		method := http.MethodGet
		if m, ok := cfg["method"].(string); ok && m != "" {
			method = strings.ToUpper(m)
		}
		rawURL, _ := cfg["url"].(string)
		return doRequest(method, rawURL, cfg, cfg["data"])
	})

	// crypto-js subset shim
	cryptoObj := vm.NewObject()
	_ = cryptoObj.Set("MD5", func(s string) string {
		sum := md5.Sum([]byte(s))
		return hex.EncodeToString(sum[:])
	})
	_ = cryptoObj.Set("SHA1", func(s string) string {
		sum := sha1.Sum([]byte(s))
		return hex.EncodeToString(sum[:])
	})
	_ = cryptoObj.Set("SHA256", func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])
	})
	encObj := vm.NewObject()
	b64Obj := vm.NewObject()
	_ = b64Obj.Set("stringify", func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) })
	_ = b64Obj.Set("parse", func(s string) string {
		b, _ := base64.StdEncoding.DecodeString(s)
		return string(b)
	})
	_ = encObj.Set("Base64", b64Obj)
	_ = cryptoObj.Set("enc", encObj)

	// he HTML entity decoder shim
	heObj := vm.NewObject()
	_ = heObj.Set("decode", func(s string) string {
		return html.UnescapeString(s)
	})

	// Controlled host extractor bridge (disabled by default until admin grants permission).
	extractorObj := vm.NewObject()
	_ = extractorObj.Set("search", func(call goja.FunctionCall) goja.Value {
		if !p.allowExtractor || p.extractor == nil {
			panic(vm.NewGoError(fmt.Errorf("extractor permission not granted for plugin %s", p.meta.ID)))
		}
		if len(call.Arguments) < 2 {
			panic(vm.NewTypeError("xmusic.extractor.search(prefix, query, count?) requires prefix and query"))
		}
		prefix := call.Argument(0).String()
		query := call.Argument(1).String()
		count := 15
		if len(call.Arguments) > 2 && !goja.IsUndefined(call.Argument(2)) && !goja.IsNull(call.Argument(2)) {
			count = int(call.Argument(2).ToInteger())
		}
		res, err := p.extractor.BridgeSearch(ctx, prefix, query, count)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		items := make([]any, 0, len(res.Items))
		for _, it := range res.Items {
			items = append(items, map[string]any{
				"id":       it.ExternalID,
				"title":    it.Title,
				"artist":   it.Author,
				"artwork":  it.CoverURL,
				"duration": it.DurationMS / 1000,
			})
		}
		return vm.ToValue(map[string]any{"data": items, "isEnd": !res.HasMore})
	})
	_ = extractorObj.Set("resolve", func(call goja.FunctionCall) goja.Value {
		if !p.allowExtractor || p.extractor == nil {
			panic(vm.NewGoError(fmt.Errorf("extractor permission not granted for plugin %s", p.meta.ID)))
		}
		if len(call.Arguments) < 1 {
			panic(vm.NewTypeError("xmusic.extractor.resolve(url, opts?) requires url"))
		}
		rawURL := call.Argument(0).String()
		quality := "high"
		referer := ""
		if len(call.Arguments) > 1 && !goja.IsUndefined(call.Argument(1)) && !goja.IsNull(call.Argument(1)) {
			if m, ok := call.Argument(1).Export().(map[string]any); ok {
				if q, ok := m["quality"].(string); ok && q != "" {
					quality = q
				}
				if r, ok := m["referer"].(string); ok {
					referer = r
				}
			}
		}
		info, err := p.extractor.BridgeResolve(ctx, rawURL, quality, referer)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		hdrOut := make(map[string]any, len(info.Headers))
		for k, v := range info.Headers {
			hdrOut[k] = v
		}
		return vm.ToValue(map[string]any{
			"url":     info.URL,
			"format":  info.Format,
			"codec":   info.Codec,
			"bitrate": info.BitrateKbps,
			"headers": hdrOut,
		})
	})
	_ = extractorObj.Set("probe", func(call goja.FunctionCall) goja.Value {
		if !p.allowExtractor || p.extractor == nil {
			panic(vm.NewGoError(fmt.Errorf("extractor permission not granted for plugin %s", p.meta.ID)))
		}
		if len(call.Arguments) < 1 {
			panic(vm.NewTypeError("xmusic.extractor.probe(url, opts?) requires url"))
		}
		rawURL := call.Argument(0).String()
		flatPlaylist := false
		quality := "high"
		referer := ""
		if len(call.Arguments) > 1 && !goja.IsUndefined(call.Argument(1)) && !goja.IsNull(call.Argument(1)) {
			if m, ok := call.Argument(1).Export().(map[string]any); ok {
				if fp, ok := m["flatPlaylist"].(bool); ok {
					flatPlaylist = fp
				}
				if fp, ok := m["flat_playlist"].(bool); ok {
					flatPlaylist = fp
				}
				if q, ok := m["quality"].(string); ok && q != "" {
					quality = q
				}
				if r, ok := m["referer"].(string); ok {
					referer = r
				}
			}
		}
		res, err := p.extractor.BridgeProbe(ctx, rawURL, flatPlaylist, quality, referer)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(res)
	})
	xmusicObj := vm.NewObject()
	_ = xmusicObj.Set("extractor", extractorObj)
	_ = vm.Set("xmusic", xmusicObj)

	_ = vm.Set("require", func(call goja.FunctionCall) goja.Value {
		name := call.Argument(0).String()
		switch name {
		case "xmusic":
			return xmusicObj
		case "axios":
			return axiosObj
		case "crypto-js":
			return cryptoObj
		case "he":
			return heObj
		default:
			panic(vm.NewTypeError(fmt.Sprintf("module %q is not allowed in XMusic sandbox", name)))
		}
	})
}

func (p *Plugin) axiosRequest(ctx context.Context, vm *goja.Runtime, method, rawURL string, opts map[string]any, bodyData any) map[string]any {
	var bodyReader io.Reader
	if bodyData != nil {
		switch v := bodyData.(type) {
		case string:
			bodyReader = strings.NewReader(v)
		default:
			b, _ := json.Marshal(v)
			bodyReader = bytes.NewReader(b)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
	if err != nil {
		panic(vm.NewGoError(err))
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; XMusic-Plugin/0.2)")
	if headers, ok := opts["headers"].(map[string]any); ok {
		for k, v := range headers {
			req.Header.Set(k, fmt.Sprint(v))
		}
	}
	if params, ok := opts["params"].(map[string]any); ok && len(params) > 0 {
		q := req.URL.Query()
		for k, v := range params {
			q.Set(k, fmt.Sprint(v))
		}
		req.URL.RawQuery = q.Encode()
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		panic(vm.NewGoError(err))
	}
	defer resp.Body.Close()

	// Cap plugin HTTP response body to 4 MB.
	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		panic(vm.NewGoError(err))
	}
	var parsed any = string(rawBytes)
	var jsVal any
	if json.Unmarshal(rawBytes, &jsVal) == nil {
		parsed = jsVal
	}

	hdrs := make(map[string]string, len(resp.Header))
	for k, vals := range resp.Header {
		if len(vals) > 0 {
			hdrs[strings.ToLower(k)] = vals[0]
		}
	}
	return map[string]any{
		"status":  resp.StatusCode,
		"data":    parsed,
		"headers": hdrs,
	}
}

func resolveMaybePromise(vm *goja.Runtime, val goja.Value) (goja.Value, error) {
	if val == nil || goja.IsUndefined(val) || goja.IsNull(val) {
		return goja.Undefined(), nil
	}
	if pr, ok := val.Export().(*goja.Promise); ok {
		switch pr.State() {
		case goja.PromiseStateFulfilled:
			return pr.Result(), nil
		case goja.PromiseStateRejected:
			return nil, fmt.Errorf("plugin promise rejected: %v", pr.Result().Export())
		default:
			return nil, fmt.Errorf("plugin promise remained pending (async timers not supported in sandbox)")
		}
	}
	return val, nil
}

func (p *Plugin) Search(ctx context.Context, req source.SearchRequest) (*source.SearchResult, error) {
	if p.meta.Capabilities&source.CapSearch == 0 {
		return &source.SearchResult{Items: []source.SearchItem{}, Page: req.Page}, nil
	}
	if req.Page <= 0 {
		req.Page = 1
	}

	out := &source.SearchResult{Items: []source.SearchItem{}, Page: req.Page}
	err := p.withVM(ctx, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("search"))
		if !ok {
			return fmt.Errorf("plugin search is not callable")
		}
		ret, err := fn(exports, vm.ToValue(req.Keyword), vm.ToValue(req.Page), vm.ToValue("music"))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		exported, ok := resolved.Export().(map[string]any)
		if !ok {
			return nil
		}
		if isEnd, ok := exported["isEnd"].(bool); ok {
			out.HasMore = !isEnd
		}
		if rawList, ok := exported["data"].([]any); ok {
			for _, elem := range rawList {
				m, ok := elem.(map[string]any)
				if !ok {
					continue
				}
				extID := fmt.Sprint(m["id"])
				if extID == "" || extID == "<nil>" {
					continue
				}
				title := strAny(m["title"])
				artist := strAny(m["artist"])
				cover := strAny(m["artwork"])
				var durMS int64
				switch d := m["duration"].(type) {
				case int64:
					durMS = d * 1000
				case float64:
					durMS = int64(d * 1000)
				}
				out.Items = append(out.Items, source.SearchItem{
					SourceID:   p.meta.ID,
					ExternalID: extID,
					Title:      title,
					Author:     artist,
					CoverURL:   cover,
					DurationMS: durMS,
				})
			}
		}
		return nil
	})
	return out, err
}

func (p *Plugin) ResolveItem(ctx context.Context, ref source.SourceRef) (*source.MediaItem, error) {
	if p.meta.Capabilities&source.CapResolveItem == 0 {
		return nil, fmt.Errorf("plugin %s does not support ResolveItem", p.meta.ID)
	}
	var item *source.MediaItem
	err := p.withVMTimeout(ctx, 45*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("resolveItem"))
		if !ok {
			return fmt.Errorf("plugin resolveItem is not callable")
		}
		ret, err := fn(exports, vm.ToValue(map[string]any{
			"source_id":   p.meta.ID,
			"external_id": ref.ExternalID,
			"sub_id":      ref.SubID,
			"extra":       ref.Extra,
		}))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		m, ok := resolved.Export().(map[string]any)
		if !ok {
			return fmt.Errorf("plugin resolveItem returned invalid object")
		}
		mi := parseMediaItem(p.meta.ID, m)
		item = &mi
		return nil
	})
	return item, err
}

func (p *Plugin) ResolveCollection(ctx context.Context, ref source.SourceRef) (*source.CollectionBundle, error) {
	if p.meta.Capabilities&source.CapResolveCollection == 0 {
		if p.meta.Capabilities&source.CapResolveItem != 0 {
			mi, err := p.ResolveItem(ctx, ref)
			if err != nil {
				return nil, err
			}
			return &source.CollectionBundle{
				SourceID:     p.meta.ID,
				ExternalID:   mi.ExternalID,
				Kind:         "single",
				Title:        mi.Title,
				CoverURL:     mi.CoverURL,
				Description:  mi.Description,
				UploaderName: mi.UploaderName,
				UploaderID:   mi.UploaderID,
				Items:        []source.MediaItem{*mi},
			}, nil
		}
		return nil, fmt.Errorf("plugin %s does not support ResolveCollection", p.meta.ID)
	}
	var bundle *source.CollectionBundle
	err := p.withVMTimeout(ctx, 60*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("resolveCollection"))
		if !ok {
			return fmt.Errorf("plugin resolveCollection is not callable")
		}
		ret, err := fn(exports, vm.ToValue(map[string]any{
			"source_id":   p.meta.ID,
			"external_id": ref.ExternalID,
			"sub_id":      ref.SubID,
			"extra":       ref.Extra,
		}))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		m, ok := resolved.Export().(map[string]any)
		if !ok {
			return fmt.Errorf("plugin resolveCollection returned invalid object")
		}
		b := &source.CollectionBundle{
			SourceID:     p.meta.ID,
			ExternalID:   firstNonEmptyStr(strAny(m["external_id"]), strAny(m["id"]), ref.ExternalID),
			Kind:         firstNonEmptyStr(strAny(m["kind"]), "single"),
			Title:        strAny(m["title"]),
			CoverURL:     firstNonEmptyStr(strAny(m["cover_url"]), strAny(m["cover"])),
			Description:  strAny(m["description"]),
			UploaderName: firstNonEmptyStr(strAny(m["uploader_name"]), strAny(m["artist"])),
			UploaderID:   strAny(m["uploader_id"]),
		}
		for _, elem := range toSliceAny(m["items"]) {
			if im, ok := elem.(map[string]any); ok {
				b.Items = append(b.Items, parseMediaItem(p.meta.ID, im))
			}
		}
		bundle = b
		return nil
	})
	return bundle, err
}

func (p *Plugin) GetTimelineEvidence(ctx context.Context, ref source.SourceRef) (*source.TimelineEvidence, error) {
	if p.meta.Capabilities&source.CapTimelineEvidence == 0 {
		return &source.TimelineEvidence{}, nil
	}
	out := &source.TimelineEvidence{}
	err := p.withVMTimeout(ctx, 45*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("getTimelineEvidence"))
		if !ok {
			return nil
		}
		ret, err := fn(exports, vm.ToValue(map[string]any{
			"source_id":   p.meta.ID,
			"external_id": ref.ExternalID,
			"sub_id":      ref.SubID,
			"extra":       ref.Extra,
		}))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		m, ok := resolved.Export().(map[string]any)
		if !ok {
			return nil
		}
		out.Description = strAny(m["description"])
		for _, elem := range toSliceAny(m["view_points"]) {
			if vmMap, ok := elem.(map[string]any); ok {
				out.ViewPoints = append(out.ViewPoints, source.ViewPoint{
					Title:   strAny(vmMap["title"]),
					StartMS: int64Any(vmMap["start_ms"]),
					EndMS:   int64Any(vmMap["end_ms"]),
				})
			}
		}
		for _, elem := range toSliceAny(m["comments"]) {
			if cm, ok := elem.(map[string]any); ok {
				pinned, _ := cm["is_pinned"].(bool)
				out.Comments = append(out.Comments, source.CommentItem{
					Content:  strAny(cm["content"]),
					IsPinned: pinned,
					Likes:    int64Any(cm["likes"]),
				})
			}
		}
		return nil
	})
	return out, err
}

func (p *Plugin) GetStreamInfo(ctx context.Context, ref source.SourceRef, opt source.StreamOption) (*source.StreamInfo, error) {
	if p.meta.Capabilities&source.CapStream == 0 {
		return nil, fmt.Errorf("plugin %s does not support streaming", p.meta.ID)
	}
	quality := opt.Quality
	if quality == "" {
		quality = "standard"
	}

	var info *source.StreamInfo
	err := p.withVMTimeout(ctx, 45*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("getMediaSource"))
		if !ok {
			return fmt.Errorf("plugin getMediaSource is not callable")
		}
		musicItem := map[string]any{
			"id":       ref.ExternalID,
			"sub_id":   ref.SubID,
			"platform": p.meta.Name,
		}
		if ref.Extra != "" {
			var extra map[string]any
			if json.Unmarshal([]byte(ref.Extra), &extra) == nil {
				for k, v := range extra {
					musicItem[k] = v
				}
			}
		}
		ret, err := fn(exports, vm.ToValue(musicItem), vm.ToValue(quality))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		m, ok := resolved.Export().(map[string]any)
		if !ok {
			return fmt.Errorf("plugin getMediaSource returned invalid object")
		}
		u := strings.TrimSpace(strAny(m["url"]))
		if u == "" {
			return fmt.Errorf("plugin getMediaSource returned empty url")
		}
		hdrs := map[string]string{}
		switch rawH := m["headers"].(type) {
		case map[string]any:
			for k, v := range rawH {
				hdrs[k] = fmt.Sprint(v)
			}
		case map[string]string:
			for k, v := range rawH {
				hdrs[k] = v
			}
		}
		format := strings.TrimSpace(strAny(m["format"]))
		if format == "" {
			format = "mp3"
		}
		codec := strings.TrimSpace(strAny(m["codec"]))
		var bitrate int
		switch b := m["bitrate"].(type) {
		case int64:
			bitrate = int(b)
		case float64:
			bitrate = int(b)
		}
		info = &source.StreamInfo{
			URL:         u,
			Format:      format,
			Codec:       codec,
			BitrateKbps: bitrate,
			Headers:     hdrs,
			ExpiresAt:   time.Now().Add(30 * time.Minute).UnixMilli(),
		}
		return nil
	})
	return info, err
}

func (p *Plugin) GetLyrics(ctx context.Context, title, artist, externalID string) (string, error) {
	det, err := p.GetLyricDetail(ctx, title, artist, externalID, 0)
	if err != nil || det == nil {
		return "", err
	}
	return det.Content, nil
}

func (p *Plugin) GetLyricDetail(ctx context.Context, title, artist, externalID string, durationMS int64) (*source.LyricDetail, error) {
	if p.meta.Capabilities&source.CapLyrics == 0 {
		return nil, nil
	}
	var out *source.LyricDetail
	err := p.withVMTimeout(ctx, 20*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("getLyric"))
		if !ok {
			return nil
		}
		ret, err := fn(exports, vm.ToValue(map[string]any{
			"id":       externalID,
			"title":    title,
			"artist":   artist,
			"duration": durationMS / 1000,
			"platform": p.meta.Name,
		}))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		if m, ok := resolved.Export().(map[string]any); ok {
			content := firstNonEmptyStr(strAny(m["rawLrc"]), strAny(m["lrc"]), strAny(m["content"]))
			if content == "" {
				return nil
			}
			trans := firstNonEmptyStr(strAny(m["transLrc"]), strAny(m["translation"]), strAny(m["tlyric"]))
			prov := firstNonEmptyStr(strAny(m["provider"]), p.meta.ID)
			out = &source.LyricDetail{
				Provider:    prov,
				Format:      strAny(m["format"]),
				Content:     content,
				Translation: trans,
			}
		}
		return nil
	})
	return out, err
}

func (p *Plugin) GetCover(ctx context.Context, title, artist string) (*source.CoverCandidate, error) {
	if p.meta.Capabilities&source.CapCover == 0 {
		return nil, nil
	}
	var out *source.CoverCandidate
	err := p.withVMTimeout(ctx, 20*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("getCover"))
		if !ok {
			return nil
		}
		ret, err := fn(exports, vm.ToValue(title), vm.ToValue(artist))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		if m, ok := resolved.Export().(map[string]any); ok {
			u := firstNonEmptyStr(strAny(m["cover_url"]), strAny(m["url"]))
			if u == "" || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) {
				return nil
			}
			out = &source.CoverCandidate{
				CoverURL: u,
				Source:   firstNonEmptyStr(strAny(m["source"]), p.meta.ID),
				Score:    float64Any(m["score"]),
			}
		}
		return nil
	})
	return out, err
}

func (p *Plugin) GetCharts(ctx context.Context) ([]source.ChartDefinition, error) {
	if p.meta.Capabilities&source.CapCharts == 0 {
		return nil, nil
	}
	var out []source.ChartDefinition
	err := p.withVMTimeout(ctx, 30*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("getCharts"))
		if !ok {
			return nil
		}
		ret, err := fn(exports)
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		for _, elem := range toSliceAny(resolved.Export()) {
			m, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			id := strAny(m["id"])
			if id == "" {
				continue
			}
			out = append(out, source.ChartDefinition{
				ID:          id,
				Platform:    firstNonEmptyStr(strAny(m["platform"]), p.meta.ID),
				Name:        firstNonEmptyStr(strAny(m["name"]), id),
				Description: strAny(m["description"]),
				CoverURL:    firstNonEmptyStr(strAny(m["cover_url"]), strAny(m["cover"])),
			})
		}
		return nil
	})
	return out, err
}

func (p *Plugin) GetChartTracks(ctx context.Context, chartID string) ([]source.ChartTrackItem, error) {
	if p.meta.Capabilities&source.CapCharts == 0 {
		return nil, nil
	}
	var out []source.ChartTrackItem
	err := p.withVMTimeout(ctx, 45*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("getChartTracks"))
		if !ok {
			return nil
		}
		ret, err := fn(exports, vm.ToValue(chartID))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		for i, elem := range toSliceAny(resolved.Export()) {
			m, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			title := strAny(m["title"])
			if title == "" {
				continue
			}
			rank := int(int64Any(m["rank_no"]))
			if rank <= 0 {
				rank = i + 1
			}
			durMS := int64Any(m["duration_ms"])
			if durMS <= 0 {
				durMS = int64Any(m["duration"]) * 1000
			}
			out = append(out, source.ChartTrackItem{
				RankNo:     rank,
				Title:      title,
				Artist:     strAny(m["artist"]),
				Album:      strAny(m["album"]),
				DurationMS: durMS,
				CoverURL:   firstNonEmptyStr(strAny(m["cover_url"]), strAny(m["cover"]), strAny(m["artwork"])),
				ExternalID: firstNonEmptyStr(strAny(m["external_id"]), strAny(m["id"])),
			})
		}
		return nil
	})
	return out, err
}

func (p *Plugin) GetCatalog(ctx context.Context, cursor string, pageSize int) (*source.CatalogPage, error) {
	if p.meta.Capabilities&source.CapCatalog == 0 {
		return nil, nil
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	var out *source.CatalogPage
	err := p.withVMTimeout(ctx, 45*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("getCatalog"))
		if !ok {
			return nil
		}
		ret, err := fn(exports, vm.ToValue(cursor), vm.ToValue(pageSize))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil {
			return err
		}
		m, ok := resolved.Export().(map[string]any)
		if !ok {
			return nil
		}
		page := &source.CatalogPage{
			NextCursor: firstNonEmptyStr(strAny(m["next_cursor"]), strAny(m["nextCursor"])),
		}
		if hm, ok := m["has_more"].(bool); ok {
			page.HasMore = hm
		} else if hm, ok := m["hasMore"].(bool); ok {
			page.HasMore = hm
		}
		for _, elem := range toSliceAny(m["items"]) {
			im, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			title := strAny(im["title"])
			if title == "" {
				continue
			}
			durMS := int64Any(im["duration_ms"])
			if durMS <= 0 {
				durMS = int64Any(im["duration"]) * 1000
			}
			var tags []string
			for _, t := range toSliceAny(im["tags"]) {
				if ts := strAny(t); ts != "" {
					tags = append(tags, ts)
				}
			}
			page.Items = append(page.Items, source.CatalogSongItem{
				SourcePlatform: firstNonEmptyStr(strAny(im["source_platform"]), strAny(im["platform"]), p.meta.ID),
				ExternalID:     firstNonEmptyStr(strAny(im["external_id"]), strAny(im["id"])),
				Title:          title,
				Artist:         strAny(im["artist"]),
				Album:          strAny(im["album"]),
				DurationMS:     durMS,
				CoverURL:       firstNonEmptyStr(strAny(im["cover_url"]), strAny(im["cover"])),
				Genre:          strAny(im["genre"]),
				Mood:           strAny(im["mood"]),
				Scene:          strAny(im["scene"]),
				Language:       strAny(im["language"]),
				Era:            strAny(im["era"]),
				Tags:           tags,
				Popularity:     float64Any(im["popularity"]),
			})
		}
		out = page
		return nil
	})
	return out, err
}

func (p *Plugin) ImportPlaylist(ctx context.Context, rawURL string) (*source.ImportedPlaylist, error) {
	if p.meta.Capabilities&source.CapImportPlaylist == 0 {
		return nil, nil
	}
	var out *source.ImportedPlaylist
	err := p.withVMTimeout(ctx, 45*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("importPlaylist"))
		if !ok {
			return nil
		}
		ret, err := fn(exports, vm.ToValue(rawURL))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil || resolved == nil || goja.IsUndefined(resolved) || goja.IsNull(resolved) {
			return err
		}
		m, ok := resolved.Export().(map[string]any)
		if !ok {
			return nil
		}
		rawTracks := toSliceAny(m["tracks"])
		if len(rawTracks) == 0 {
			return nil
		}
		pl := &source.ImportedPlaylist{
			Platform:     firstNonEmptyStr(strAny(m["platform"]), p.meta.ID),
			ExternalID:   firstNonEmptyStr(strAny(m["external_id"]), strAny(m["id"])),
			SourceOrigin: firstNonEmptyStr(strAny(m["source_origin"]), strAny(m["sourceOrigin"])),
			Name:         firstNonEmptyStr(strAny(m["name"]), strAny(m["title"]), "导入歌单"),
			CoverURL:     firstNonEmptyStr(strAny(m["cover_url"]), strAny(m["cover"])),
			Tracks:       make([]source.ImportedPlaylistTrack, 0, len(rawTracks)),
		}
		for _, elem := range rawTracks {
			tm, ok := elem.(map[string]any)
			if !ok {
				continue
			}
			title := strAny(tm["title"])
			if title == "" {
				continue
			}
			durMS := int64Any(tm["duration_ms"])
			if durMS <= 0 {
				durMS = int64Any(tm["duration"]) * 1000
			}
			pl.Tracks = append(pl.Tracks, source.ImportedPlaylistTrack{
				ExternalID: firstNonEmptyStr(strAny(tm["external_id"]), strAny(tm["id"])),
				Title:      title,
				Artist:     strAny(tm["artist"]),
				Album:      strAny(tm["album"]),
				DurationMS: durMS,
				CoverURL:   firstNonEmptyStr(strAny(tm["cover_url"]), strAny(tm["cover"])),
			})
		}
		if len(pl.Tracks) == 0 {
			return nil
		}
		out = pl
		return nil
	})
	return out, err
}

func (p *Plugin) MatchInput(ctx context.Context, raw string) (source.SourceRef, bool, error) {
	if p.meta.Capabilities&source.CapMatchInput == 0 {
		return source.SourceRef{}, false, nil
	}
	var ref source.SourceRef
	matched := false
	err := p.withVMTimeout(ctx, 10*time.Second, func(vm *goja.Runtime, exports *goja.Object) error {
		fn, ok := goja.AssertFunction(exports.Get("matchInput"))
		if !ok {
			return nil
		}
		ret, err := fn(exports, vm.ToValue(raw))
		if err != nil {
			return err
		}
		resolved, err := resolveMaybePromise(vm, ret)
		if err != nil || resolved == nil || goja.IsUndefined(resolved) || goja.IsNull(resolved) {
			return err
		}
		m, ok := resolved.Export().(map[string]any)
		if !ok {
			return nil
		}
		extID := firstNonEmptyStr(strAny(m["external_id"]), strAny(m["id"]))
		if extID == "" {
			return nil
		}
		ref = source.SourceRef{
			SourceID:   p.meta.ID,
			ExternalID: extID,
			SubID:      firstNonEmptyStr(strAny(m["sub_id"]), strAny(m["subId"])),
			Extra:      strAny(m["extra"]),
		}
		matched = true
		return nil
	})
	return ref, matched, err
}

func parseMediaItem(srcID string, m map[string]any) source.MediaItem {
	mi := source.MediaItem{
		SourceID:     srcID,
		ExternalID:   firstNonEmptyStr(strAny(m["external_id"]), strAny(m["id"])),
		NumericID:    int64Any(m["numeric_id"]),
		Title:        strAny(m["title"]),
		Description:  strAny(m["description"]),
		CoverURL:     firstNonEmptyStr(strAny(m["cover_url"]), strAny(m["cover"]), strAny(m["artwork"])),
		UploaderName: firstNonEmptyStr(strAny(m["uploader_name"]), strAny(m["artist"]), strAny(m["author"])),
		UploaderID:   strAny(m["uploader_id"]),
		DurationMS:   int64Any(m["duration_ms"]),
		SeasonID:     int64Any(m["season_id"]),
	}
	if mi.DurationMS <= 0 {
		mi.DurationMS = int64Any(m["duration"]) * 1000
	}
	for i, elem := range toSliceAny(m["pages"]) {
		pm, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		pNo := int(int64Any(pm["page_no"]))
		if pNo <= 0 {
			pNo = i + 1
		}
		dur := int64Any(pm["duration_ms"])
		if dur <= 0 {
			dur = int64Any(pm["duration"]) * 1000
		}
		mi.Pages = append(mi.Pages, source.MediaPage{
			SubID:      firstNonEmptyStr(strAny(pm["sub_id"]), strAny(pm["id"]), fmt.Sprintf("%d", pNo)),
			PageNo:     pNo,
			Title:      firstNonEmptyStr(strAny(pm["title"]), mi.Title),
			DurationMS: dur,
		})
	}
	if len(mi.Pages) == 0 && mi.Title != "" {
		mi.Pages = []source.MediaPage{{SubID: "1", PageNo: 1, Title: mi.Title, DurationMS: mi.DurationMS}}
	}
	return mi
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func toSliceAny(v any) []any {
	if v == nil {
		return nil
	}
	switch s := v.(type) {
	case []any:
		return s
	case []map[string]any:
		out := make([]any, len(s))
		for i := range s {
			out[i] = s[i]
		}
		return out
	default:
		return nil
	}
}

func int64Any(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case float32:
		return int64(n)
	default:
		return 0
	}
}

func float64Any(v any) float64 {
	switch n := v.(type) {
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case float64:
		return n
	case float32:
		return float64(n)
	default:
		return 0
	}
}

func strVal(v goja.Value) string {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return ""
	}
	return v.String()
}

func strAny(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func isCallable(v goja.Value) bool {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return false
	}
	_, ok := goja.AssertFunction(v)
	return ok
}
