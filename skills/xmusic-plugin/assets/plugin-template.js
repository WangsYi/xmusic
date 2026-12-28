// XMusic Generic JS Plugin Template (goja sandbox).
// Copy, rename platform, and remove any functions you do not implement.
// IMPORTANT: axios calls are synchronous in XMusic's sandbox — do NOT use `await axios.*`.

const UA = "Mozilla/5.0 (compatible; XMusic-Plugin/1.0)";
const axios = require("axios");
// Optional built-in sandbox helpers:
// const cryptoJS = require("crypto-js"); // MD5, SHA1, SHA256, enc.Base64.{stringify,parse}
// const he = require("he");              // decode(htmlString)

function validDurMS(ms) {
  return !ms || (ms >= 60000 && ms <= 600000);
}

module.exports = {
  platform: "ExampleSource", // normalized ID -> "js-examplesource"
  version: "1.0.0",
  author: "YourName",

  // Optional: auto-inject Referer in /api/v1/proxy/image while plugin is enabled.
  refererRules: [
    { hostSuffix: "cdn.example.org", referer: "https://media.example.org/" },
  ],

  // Optional (bit 2048): recognize pasted URLs/IDs for POST /api/v1/index.
  matchInput(raw) {
    const s = String(raw || "").trim();
    const m = s.match(/^https:\/\/media\.example\.org\/(?:track|list)\/([A-Za-z0-9_-]+)/);
    if (!m) return null;
    return { external_id: s, sub_id: "", extra: "" };
  },

  // Optional (bit 1): search tracks (duration MUST be in seconds).
  search(query, page) {
    const p = page && page > 0 ? page : 1;
    // Example HTTP call (synchronous):
    // const resp = axios.get("https://api.example.org/search", {
    //   params: { q: String(query || "").trim(), page: p },
    //   headers: { "User-Agent": UA },
    // });
    // Or hybrid extractor bridge (requires admin allow_extractor permission):
    // return xmusic.extractor.search("demosearch:", String(query || "").trim(), 15);
    return {
      isEnd: true,
      data: [
        {
          id: "track-1",
          title: String(query || "Sample Track") + " (p" + p + ")",
          artist: "Example Artist",
          artwork: "https://cdn.example.org/cover.jpg",
          duration: 210,
        },
      ],
    };
  },

  // Optional (bit 2): resolve metadata and pages for one item.
  resolveItem(ref) {
    const extID = String((ref && ref.external_id) || "");
    return {
      external_id: extID,
      title: "Sample Track",
      description: "",
      cover_url: "https://cdn.example.org/cover.jpg",
      uploader_name: "Example Artist",
      duration_ms: 210000,
      pages: [{ sub_id: "1", page_no: 1, title: "Sample Track", duration_ms: 210000 }],
    };
  },

  // Optional (bit 4): resolve single item, multi-P, playlist, or collection.
  resolveCollection(ref) {
    const item = this.resolveItem(ref);
    return {
      external_id: item.external_id,
      kind: "single", // single | multi_p | season | fav | playlist
      title: item.title,
      cover_url: item.cover_url,
      description: item.description,
      uploader_name: item.uploader_name,
      items: [item],
    };
  },

  // Optional (bit 8): supply chapters/description/comments for >= 8m compilation slicing.
  getTimelineEvidence(ref) {
    return {
      description: "",
      view_points: [], // [{ title, start_ms, end_ms }]
      comments: [],    // [{ content, is_pinned, likes }] — fetch lazily only when needed
    };
  },

  // Optional (bit 16): resolve playable stream URL (item.sub_id holds page/sub ID).
  getMediaSource(item, quality) {
    const id = String((item && item.id) || "");
    // Or: return xmusic.extractor.resolve(id, { quality: quality || "high" });
    return {
      url: "https://cdn.example.org/audio/" + encodeURIComponent(id) + ".m4a",
      format: "m4a",
      codec: "mp4a",
      bitrate: 192,
      headers: { "User-Agent": UA, Referer: "https://media.example.org/" },
    };
  },

  // Optional (bit 32): cross-source lyrics lookup (duration is in seconds).
  getLyric(item) {
    const title = String((item && item.title) || "").trim();
    if (!title) return null;
    return {
      rawLrc: "[00:00.00]" + title,
      transLrc: "",
      provider: "example",
    };
  },

  // Optional (bit 128): cover artwork lookup.
  getCover(title, artist) {
    if (!title) return null;
    return {
      cover_url: "https://cdn.example.org/cover.jpg",
      source: "example",
      score: 85,
    };
  },

  // Optional (bit 256): charts requires BOTH getCharts AND getChartTracks.
  getCharts() {
    return [{ id: "example_hot", platform: "example", name: "Example Hot", description: "" }];
  },
  getChartTracks(chartId) {
    if (chartId !== "example_hot") return [];
    const list = [{ title: "Sample Track", artist: "Example Artist", album: "", duration_ms: 210000, cover_url: "" }];
    return list
      .filter((t) => t.title && validDurMS(t.duration_ms))
      .map((t, i) => ({ rank_no: i + 1, title: t.title, artist: t.artist, album: t.album, duration_ms: t.duration_ms, cover_url: t.cover_url }));
  },

  // Optional (bit 512): paginated discovery catalog (cursor is persisted per plugin).
  getCatalog(cursor, pageSize) {
    const page = Math.max(0, parseInt(String(cursor || "0"), 10) || 0);
    return {
      items: [],
      next_cursor: String(page + 1),
      has_more: false,
    };
  },

  // Optional (bit 1024): parse external playlist URLs.
  importPlaylist(rawURL) {
    if (String(rawURL || "").indexOf("media.example.org/playlist/") < 0) return null;
    return {
      platform: "example",
      external_id: "pl-1",
      name: "Imported Playlist",
      cover_url: "",
      tracks: [{ external_id: "t-1", title: "Sample Track", artist: "Example Artist", duration_ms: 210000 }],
    };
  },
};
