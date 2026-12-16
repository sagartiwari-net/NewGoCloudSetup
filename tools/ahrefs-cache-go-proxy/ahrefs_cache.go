package main

// Disk cache for Ahrefs /v4 data responses (SANDBOX → merge later).
//
//   - Only user-independent report endpoints are cached (see acClassify).
//   - Two classes with separate disk caps: "domain" (se*, default 85 GB) and "keyword" (ke*, tkGetSerpDates, default 15 GB).
//   - Storage = append-only segment files, zstd-compressed records, in-memory index keyed by a
//     128-bit hash. No TTL deletes: when a class is full the OLDEST segment is evicted, with
//     second-chance (entries served since they were written are copied forward), i.e. LRU-ish.
//   - A small in-RAM LRU of decompressed bodies serves the hottest items without touching disk.
//   - Cache hits still flow through the normal credit/limit code (a fake upstream response).
//   - "Fresh": cookie tm_fresh=1 bypasses the read and overwrites the entry (rate limited per user).

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	acSegmentBytes = 64 << 20
	acMaxBody      = 8 << 20
	acHeaderFixed  = 16 + 4 + 4 + 4 + 4 + 1 // key, clen, rlen, created, expires, ctypeLen
)

type acKey [16]byte

type acEntry struct {
	seg     uint32
	off     int64 // offset of record start
	clen    uint32
	rlen    uint32
	created uint32
	expires uint32 // 0 = never (unix secs; set from signed rows' notAfter)
	ctype   string
	hit     uint32 // atomic: served since written (second chance)
}

type acSeg struct {
	id   uint32
	f    *os.File
	size int64
	keys []acKey
}

type acClassStore struct {
	name  string
	dir   string
	cap   int64
	mu    sync.RWMutex
	idx   map[acKey]*acEntry
	segs  map[uint32]*acSeg
	head  *acSeg
	nextS uint32
	used  int64

	hits, misses, stores, evicted, fresh int64
}

type acHotItem struct {
	key   acKey
	body  []byte
	ctype string
}

type acCache struct {
	enc    *zstd.Encoder
	dec    *zstd.Decoder
	cls    map[string]*acClassStore
	hotMu  sync.Mutex
	hot    map[acKey]*list.Element
	hotL   *list.List
	hotB   int64
	hotCap int64

	pendMu  sync.Mutex
	pending map[acKey]*acPending
	pendB   int
	jobs    chan *acPending

	freshMu  sync.Mutex
	freshLog map[string][]time.Time
	freshMax int
}

var acInst *acCache

func acEnvGB(name string, def float64) int64 {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
			return int64(f * float64(1<<30))
		}
	}
	return int64(def * float64(1<<30))
}

func acInit() {
	if os.Getenv("AHREFS_CACHE") == "0" {
		log.Printf("[CACHE] disabled (AHREFS_CACHE=0)")
		return
	}
	root := os.Getenv("AHREFS_CACHE_DIR")
	if root == "" {
		root = "disk-cache"
	}
	baInit(root)
	enc, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBetterCompression))
	dec, _ := zstd.NewReader(nil)
	c := &acCache{
		enc: enc, dec: dec, cls: map[string]*acClassStore{},
		hot: map[acKey]*list.Element{}, hotL: list.New(),
		hotCap:   acEnvGB("AHREFS_CACHE_HOT_GB", 0.25),
		freshLog: map[string][]time.Time{}, freshMax: 10,
	}
	if v, err := strconv.Atoi(os.Getenv("AHREFS_CACHE_FRESH_PER_HOUR")); err == nil && v > 0 {
		c.freshMax = v
	}
	for name, capB := range map[string]int64{
		"domain":  acEnvGB("AHREFS_CACHE_DOMAIN_GB", 95),
		"keyword": acEnvGB("AHREFS_CACHE_KEYWORD_GB", 5),
	} {
		cs := &acClassStore{name: name, dir: filepath.Join(root, name), cap: capB,
			idx: map[acKey]*acEntry{}, segs: map[uint32]*acSeg{}}
		if err := os.MkdirAll(cs.dir, 0o755); err != nil {
			log.Printf("[CACHE] mkdir %s: %v", cs.dir, err)
			return
		}
		cs.load()
		c.cls[name] = cs
		log.Printf("[CACHE] class=%s cap=%.2fGB entries=%d used=%.1fMB", name, float64(cs.cap)/(1<<30), len(cs.idx), float64(cs.used)/(1<<20))
	}
	c.startPacker()
	acInst = c
}

// ── segment storage ─────────────────────────────────────────────────────────

func (cs *acClassStore) segPath(id uint32) string {
	return filepath.Join(cs.dir, fmt.Sprintf("seg-%08d.dat", id))
}

func (cs *acClassStore) load() {
	ents, _ := os.ReadDir(cs.dir)
	var ids []int
	for _, e := range ents {
		var id int
		if n, _ := fmt.Sscanf(e.Name(), "seg-%08d.dat", &id); n == 1 {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	for _, id := range ids {
		f, err := os.OpenFile(cs.segPath(uint32(id)), os.O_RDWR, 0o644)
		if err != nil {
			continue
		}
		seg := &acSeg{id: uint32(id), f: f}
		var off int64
		hdr := make([]byte, acHeaderFixed)
		for {
			if _, err := f.ReadAt(hdr, off); err != nil {
				break
			}
			var k acKey
			copy(k[:], hdr[:16])
			clen := binary.BigEndian.Uint32(hdr[16:20])
			rlen := binary.BigEndian.Uint32(hdr[20:24])
			created := binary.BigEndian.Uint32(hdr[24:28])
			expires := binary.BigEndian.Uint32(hdr[28:32])
			ctl := int64(hdr[32])
			ct := make([]byte, ctl)
			if _, err := f.ReadAt(ct, off+acHeaderFixed); err != nil {
				break
			}
			recLen := acHeaderFixed + ctl + int64(clen)
			if clen == 0 || clen > acMaxBody*2 {
				break
			}
			if st, _ := f.Stat(); st != nil && off+recLen > st.Size() {
				break // truncated tail
			}
			if old, ok := cs.idx[k]; ok { // newer record supersedes
				cs.used -= int64(acHeaderFixed) + int64(len(old.ctype)) + int64(old.clen)
			}
			cs.idx[k] = &acEntry{seg: seg.id, off: off, clen: clen, rlen: rlen, created: created, expires: expires, ctype: string(ct)}
			seg.keys = append(seg.keys, k)
			cs.used += recLen
			off += recLen
		}
		f.Truncate(off)
		seg.size = off
		cs.segs[seg.id] = seg
		cs.head = seg
		cs.nextS = seg.id + 1
	}
	if cs.head != nil && cs.head.size >= acSegmentBytes {
		cs.head = nil
	}
}

func (cs *acClassStore) newHeadLocked() error {
	id := cs.nextS
	cs.nextS++
	f, err := os.OpenFile(cs.segPath(id), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	seg := &acSeg{id: id, f: f}
	cs.segs[id] = seg
	cs.head = seg
	return nil
}

func (cs *acClassStore) appendLocked(k acKey, ctype string, comp []byte, rlen uint32, created uint32, expires uint32, hit uint32) error {
	rec := make([]byte, 0, acHeaderFixed+len(ctype)+len(comp))
	rec = append(rec, k[:]...)
	var b4 [4]byte
	binary.BigEndian.PutUint32(b4[:], uint32(len(comp)))
	rec = append(rec, b4[:]...)
	binary.BigEndian.PutUint32(b4[:], rlen)
	rec = append(rec, b4[:]...)
	binary.BigEndian.PutUint32(b4[:], created)
	rec = append(rec, b4[:]...)
	binary.BigEndian.PutUint32(b4[:], expires)
	rec = append(rec, b4[:]...)
	rec = append(rec, byte(len(ctype)))
	rec = append(rec, ctype...)
	rec = append(rec, comp...)
	if cs.head == nil || cs.head.size+int64(len(rec)) > acSegmentBytes {
		if err := cs.newHeadLocked(); err != nil {
			return err
		}
	}
	h := cs.head
	if _, err := h.f.WriteAt(rec, h.size); err != nil {
		return err
	}
	if old, ok := cs.idx[k]; ok {
		cs.used -= int64(acHeaderFixed) + int64(len(old.ctype)) + int64(old.clen)
	}
	cs.idx[k] = &acEntry{seg: h.id, off: h.size, clen: uint32(len(comp)), rlen: rlen, created: created, expires: expires, ctype: ctype, hit: hit}
	h.keys = append(h.keys, k)
	h.size += int64(len(rec))
	cs.used += int64(len(rec))
	return nil
}

// evictLocked frees space by dropping the oldest sealed segment(s); entries that were served
// since being written get a second chance (copied to the head).
func (cs *acClassStore) evictLocked(need int64) {
	for cs.used+need > cs.cap && len(cs.segs) > 1 {
		var oldest *acSeg
		for _, s := range cs.segs {
			if s == cs.head {
				continue
			}
			if oldest == nil || s.id < oldest.id {
				oldest = s
			}
		}
		if oldest == nil {
			return
		}
		for _, k := range oldest.keys {
			e, ok := cs.idx[k]
			if !ok || e.seg != oldest.id {
				continue // superseded elsewhere
			}
			if atomic.LoadUint32(&e.hit) > 0 {
				buf := make([]byte, e.clen)
				if _, err := oldest.f.ReadAt(buf, e.off+int64(acHeaderFixed)+int64(len(e.ctype))); err == nil {
					oldKey := e
					cs.used -= int64(acHeaderFixed) + int64(len(oldKey.ctype)) + int64(oldKey.clen)
					delete(cs.idx, k)
					if cs.appendLocked(k, e.ctype, buf, e.rlen, e.created, e.expires, 0) == nil {
						continue
					}
				}
			}
			cs.used -= int64(acHeaderFixed) + int64(len(e.ctype)) + int64(e.clen)
			delete(cs.idx, k)
			cs.evicted++
		}
		oldest.f.Close()
		os.Remove(cs.segPath(oldest.id))
		delete(cs.segs, oldest.id)
	}
}

// ── public API ──────────────────────────────────────────────────────────────

// acClassify returns the cache class for a request, or "" when it must never be cached.
func acClassify(r *http.Request) string {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		return ""
	}
	if !strings.HasPrefix(r.URL.Path, "/v4/") {
		return ""
	}
	name := strings.TrimPrefix(r.URL.Path, "/v4/")
	if strings.Contains(name, "/") {
		return ""
	}
	if acDeny[name] {
		return ""
	}
	switch {
	case strings.HasPrefix(name, "se"):
		return "domain"
	case strings.HasPrefix(name, "ke"):
		return "keyword"
	case name == "tkGetSerpDates":
		return "keyword"
	case name == "baTable":
		// Batch Analysis: whole request (same targets, same order) is cached. Per-target merging is
		// not safe: the response carries signed_input, a signature over the FULL target list.
		return "domain"
	}
	return ""
}

// Endpoints that look like data but depend on the account / user, or are tiny settings.
var acDeny = map[string]bool{
	"keRemainingSearches": true, "kePlan": true, "keGetKeywordLists": true, "keGetPresets": true,
	"seFilterPresetsList": true, "seGetOverviewSettings": true, "seGetBestFilters": true,
	"keSaveSettings": true, "seSaveFilterPreset": true,
}

func acReadBody(r *http.Request) []byte {
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	r.Body.Close()
	if err != nil {
		b = nil
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	return b
}

func acMakeKey(r *http.Request, body []byte) acKey {
	norm := body
	if len(body) > 0 {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		var v interface{}
		if dec.Decode(&v) == nil {
			if out, err := json.Marshal(v); err == nil {
				norm = out
			}
		}
	}
	h := sha256.New()
	h.Write([]byte(r.Method))
	h.Write([]byte{0})
	h.Write([]byte(r.URL.Path))
	h.Write([]byte{0})
	h.Write([]byte(r.URL.Query().Encode()))
	h.Write([]byte{0})
	h.Write(norm)
	var k acKey
	copy(k[:], h.Sum(nil)[:16])
	return k
}

type acLookup struct {
	class string
	key   acKey
	fresh bool
}

// acWantsFresh: cookie tm_fresh=1 asks to bypass the read; limited per user.
func (c *acCache) wantsFresh(r *http.Request, user string) bool {
	ck, err := r.Cookie("tm_fresh")
	if err != nil || ck.Value != "1" {
		return false
	}
	if user == "" {
		user = "?"
	}
	c.freshMu.Lock()
	defer c.freshMu.Unlock()
	now := time.Now()
	l := c.freshLog[user]
	kept := l[:0]
	for _, t := range l {
		if now.Sub(t) < time.Hour {
			kept = append(kept, t)
		}
	}
	// Allow the whole burst of requests for one click (same 20 s window) without extra cost.
	if len(kept) > 0 && now.Sub(kept[len(kept)-1]) < 20*time.Second {
		c.freshLog[user] = kept
		return true
	}
	if len(kept) >= c.freshMax {
		c.freshLog[user] = kept
		return false // limit reached → serve the cached copy again
	}
	c.freshLog[user] = append(kept, now)
	return true
}

func (c *acCache) hotGet(k acKey) (*acHotItem, bool) {
	c.hotMu.Lock()
	defer c.hotMu.Unlock()
	if el, ok := c.hot[k]; ok {
		c.hotL.MoveToFront(el)
		return el.Value.(*acHotItem), true
	}
	return nil, false
}

func (c *acCache) hotPut(k acKey, ctype string, body []byte) {
	if int64(len(body)) > c.hotCap/8 {
		return
	}
	c.hotMu.Lock()
	defer c.hotMu.Unlock()
	if el, ok := c.hot[k]; ok {
		c.hotB -= int64(len(el.Value.(*acHotItem).body))
		c.hotL.Remove(el)
		delete(c.hot, k)
	}
	c.hot[k] = c.hotL.PushFront(&acHotItem{key: k, body: body, ctype: ctype})
	c.hotB += int64(len(body))
	for c.hotB > c.hotCap {
		el := c.hotL.Back()
		if el == nil {
			break
		}
		it := el.Value.(*acHotItem)
		c.hotB -= int64(len(it.body))
		delete(c.hot, it.key)
		c.hotL.Remove(el)
	}
}

func (c *acCache) hotDrop(k acKey) {
	c.hotMu.Lock()
	if el, ok := c.hot[k]; ok {
		c.hotB -= int64(len(el.Value.(*acHotItem).body))
		c.hotL.Remove(el)
		delete(c.hot, k)
	}
	c.hotMu.Unlock()
}

// Get returns the decoded body + content-type on a hit.
// Has reports whether a live (not expired) entry exists, without touching stats or LRU.
func (c *acCache) Has(class string, k acKey) bool {
	cs := c.cls[class]
	if cs == nil {
		return false
	}
	if it := c.waiting(k); it != nil && it.cs == cs {
		return true
	}
	cs.mu.RLock()
	e, ok := cs.idx[k]
	cs.mu.RUnlock()
	return ok && !acExpired(e)
}

func (c *acCache) Get(class string, k acKey) ([]byte, string, bool) {
	cs := c.cls[class]
	if cs == nil {
		return nil, "", false
	}
	// written but still being packed
	if it := c.waiting(k); it != nil && it.cs == cs {
		if exp := acSignedExpiry(it.body); exp == 0 || !acExpired(&acEntry{expires: exp}) {
			atomic.AddInt64(&cs.hits, 1)
			return it.body, it.ctype, true
		}
	}
	if it, ok := c.hotGet(k); ok {
		cs.mu.RLock()
		e2, ok2 := cs.idx[k]
		if ok2 {
			atomic.StoreUint32(&e2.hit, 1)
		}
		cs.mu.RUnlock()
		if !ok2 || acExpired(e2) {
			c.hotDrop(k)
			atomic.AddInt64(&cs.misses, 1)
			return nil, "", false
		}
		atomic.AddInt64(&cs.hits, 1)
		return it.body, it.ctype, true
	}
	cs.mu.RLock()
	e, ok := cs.idx[k]
	var seg *acSeg
	if ok {
		seg = cs.segs[e.seg]
	}
	cs.mu.RUnlock()
	if !ok || seg == nil || acExpired(e) {
		atomic.AddInt64(&cs.misses, 1)
		return nil, "", false
	}
	buf := make([]byte, e.clen)
	if _, err := seg.f.ReadAt(buf, e.off+int64(acHeaderFixed)+int64(len(e.ctype))); err != nil {
		atomic.AddInt64(&cs.misses, 1)
		return nil, "", false
	}
	body, err := c.acUnpack(buf)
	if err != nil || uint32(len(body)) != e.rlen {
		atomic.AddInt64(&cs.misses, 1)
		return nil, "", false
	}
	atomic.StoreUint32(&e.hit, 1)
	atomic.AddInt64(&cs.hits, 1)
	c.hotPut(k, e.ctype, body)
	return body, e.ctype, true
}

func (c *acCache) Put(class string, k acKey, ctype string, body []byte, isFresh bool) {
	cs := c.cls[class]
	if cs == nil || len(body) == 0 || len(body) > acMaxBody || len(ctype) > 200 {
		return
	}
	it := &acPending{cs: cs, k: k, ctype: ctype, body: append([]byte(nil), body...), created: uint32(time.Now().Unix())}
	if !c.queue(it) {
		c.write(it, c.enc.EncodeAll(it.body, nil))
	}
	if isFresh {
		atomic.AddInt64(&cs.fresh, 1)
	}
	c.hotDrop(k)
}

// acStatsHandler: GET /api/disk-cache-stats (localhost only).
func acStatsHandler(w http.ResponseWriter, r *http.Request) {
	// this machine only (the panel API asks here); anything that came through nginx is refused
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(peer); ip == nil || !ip.IsLoopback() || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" {
		http.NotFound(w, r)
		return
	}
	out := map[string]interface{}{"enabled": acInst != nil}
	if acInst != nil {
		for name, cs := range acInst.cls {
			cs.mu.RLock()
			out[name] = map[string]interface{}{
				"entries": len(cs.idx), "used_mb": float64(cs.used) / (1 << 20), "cap_gb": float64(cs.cap) / (1 << 30),
				"segments": len(cs.segs), "hits": atomic.LoadInt64(&cs.hits), "misses": atomic.LoadInt64(&cs.misses),
				"stores": atomic.LoadInt64(&cs.stores), "evicted": atomic.LoadInt64(&cs.evicted), "fresh": atomic.LoadInt64(&cs.fresh),
			}
			cs.mu.RUnlock()
		}
	}
	out["batch_rows"] = map[string]interface{}{
		"on": baStore != nil, "rows_from_cache": baRowsHit.Load(), "rows_from_ahrefs": baRowsMiss.Load(),
		"requests_all_cached": baReqFull.Load(), "requests_partial": baReqPart.Load(), "requests_cold": baReqCold.Load(),
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// acStoreOK: only keep clean data responses.
func acStoreOK(status int, body []byte) bool {
	if status != 200 || len(body) == 0 {
		return false
	}
	t := bytes.TrimSpace(body)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return false
	}
	// Ahrefs wraps successes as ["Ok",...] and failures as ["Error",...] (both HTTP 200, e.g.
	// ReportsLimitReached / FairUseLimitReached). Only clean successes may enter the cache.
	if !bytes.HasPrefix(t, []byte(`["Ok"`)) {
		return false
	}
	return ahrefsUsableResult(body)
}

var acNotAfterRe = regexp.MustCompile(`\\*"notAfter\\*"\s*:\s*\\*"(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})`)

// acSignedExpiry: Ahrefs signs some rows (signatureInfo.notAfter ≈ 48 h). Such an entry must not be
// served once its earliest signature is about to expire, otherwise follow-up calls get rejected.
// Returns unix seconds (minus a 30-minute margin) or 0 when the body carries no signature.
func acSignedExpiry(body []byte) uint32 {
	var min int64
	for _, m := range acNotAfterRe.FindAllSubmatch(body, -1) {
		t, err := time.Parse("2006-01-02T15:04:05", string(m[1]))
		if err != nil {
			continue
		}
		u := t.Unix()
		if min == 0 || u < min {
			min = u
		}
	}
	if min == 0 {
		return 0
	}
	min -= 30 * 60
	if min < 1 {
		min = 1
	}
	return uint32(min)
}

// AHREFS_CACHE_CLOCK_OFFSET_HOURS (testing only) shifts "now" forward to simulate old entries.
var acClockOffset = func() time.Duration {
	if h, err := strconv.ParseFloat(os.Getenv("AHREFS_CACHE_CLOCK_OFFSET_HOURS"), 64); err == nil {
		return time.Duration(h * float64(time.Hour))
	}
	return 0
}()

func acExpired(e *acEntry) bool {
	return e.expires != 0 && uint32(time.Now().Add(acClockOffset).Unix()) >= e.expires
}
