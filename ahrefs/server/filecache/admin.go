package filecache

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func (s *Store) metaFromRecord(kind Kind, shardID, hexed string, rec *Record) EntryMeta {
	key := strings.TrimSpace(rec.Key)
	display := key
	if display == "" {
		display = hexed[:12] + "…"
	} else {
		display = DisplayKey(kind, key)
	}
	src := rec.Source
	if src == "r" {
		src = "refresh"
	} else if src == "u" {
		src = "upstream"
	}
	return EntryMeta{
		Kind:      kind,
		Key:       key,
		Display:   display,
		Hex:       hexed,
		Shard:     shardID,
		FetchedAt: rec.FetchedAt,
		LastUsed:  rec.LastUsed,
		Source:    src,
		Bytes:     len(rec.Payload),
	}
}

// Lookup returns one entry by exact storage key (O(1) hash→shard). Does not touch LRU.
func (s *Store) Lookup(kind Kind, key string) (*EntryMeta, bool, error) {
	if s == nil || !s.Enabled() || strings.TrimSpace(key) == "" {
		return nil, false, nil
	}
	shardID, hexed := hashKey(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	sh, err := s.loadShardLocked(kind, shardID)
	if err != nil {
		return nil, false, err
	}
	rec, ok := sh.ents[hexed]
	if !ok || rec == nil {
		return nil, false, nil
	}
	// Backfill plaintext key for older packed entries.
	if strings.TrimSpace(rec.Key) == "" {
		rec.Key = key
		sh.dirty = true
	}
	m := s.metaFromRecord(kind, shardID, hexed, rec)
	return &m, true, nil
}

// Delete removes one entry by exact storage key. Returns false if missing.
func (s *Store) Delete(kind Kind, key string) (bool, error) {
	if s == nil || !s.Enabled() || strings.TrimSpace(key) == "" {
		return false, nil
	}
	shardID, hexed := hashKey(key)
	return s.deleteHexLocked(kind, shardID, hexed, true)
}

// DeleteHex removes by shard+hex (for rows that lack plaintext key).
func (s *Store) DeleteHex(kind Kind, shardID, hexed string) (bool, error) {
	shardID = strings.ToLower(strings.TrimSpace(shardID))
	hexed = strings.ToLower(strings.TrimSpace(hexed))
	if s == nil || !s.Enabled() || len(shardID) != 2 || len(hexed) < 16 {
		return false, nil
	}
	return s.deleteHexLocked(kind, shardID, hexed, true)
}

func (s *Store) deleteHexLocked(kind Kind, shardID, hexed string, lock bool) (bool, error) {
	if lock {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	sh, err := s.loadShardLocked(kind, shardID)
	if err != nil {
		return false, err
	}
	if _, ok := sh.ents[hexed]; !ok {
		return false, nil
	}
	delete(sh.ents, hexed)
	s.hotDelLocked(kind, hexed)
	s.addCount(kind, -1)
	sh.dirty = true
	if err := s.flushShardLocked(sh); err != nil {
		return false, err
	}
	s.persistCountsMeta()
	return true, nil
}

// ListPage browses one kind with a cursor. limit capped at 100.
// cursor format: "shardHex" or "shardHex:afterHex" (exclusive). Empty = start at "00".
// Does not scan the whole corpus — stops after filling one page.
func (s *Store) ListPage(kind Kind, cursor string, limit int) (items []EntryMeta, nextCursor string, err error) {
	if s == nil || !s.Enabled() {
		return nil, "", nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}

	startShard := "00"
	afterHex := ""
	cursor = strings.TrimSpace(cursor)
	if cursor != "" {
		parts := strings.SplitN(cursor, ":", 2)
		startShard = strings.ToLower(parts[0])
		if len(startShard) != 2 {
			return nil, "", fmt.Errorf("bad cursor")
		}
		if len(parts) == 2 {
			afterHex = strings.ToLower(parts[1])
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	items = make([]EntryMeta, 0, limit)
	for sid := startShard; ; {
		path := s.shardPath(kind, sid)
		if _, statErr := os.Stat(path); statErr == nil || s.shards[s.shardMemKey(kind, sid)] != nil {
			sh, loadErr := s.loadShardLocked(kind, sid)
			if loadErr != nil {
				return nil, "", loadErr
			}
			hexes := make([]string, 0, len(sh.ents))
			for h := range sh.ents {
				hexes = append(hexes, h)
			}
			sort.Strings(hexes)
			for _, h := range hexes {
				if sid == startShard && afterHex != "" && h <= afterHex {
					continue
				}
				rec := sh.ents[h]
				if rec == nil {
					continue
				}
				items = append(items, s.metaFromRecord(kind, sid, h, rec))
				if len(items) >= limit {
					nextCursor = sid + ":" + h
					return items, nextCursor, nil
				}
			}
		}
		next := nextShardID(sid)
		if next == "" {
			return items, "", nil
		}
		sid = next
		afterHex = ""
		startShard = sid
	}
}

func nextShardID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if len(id) != 2 {
		return ""
	}
	var n int
	if _, err := fmt.Sscanf(id, "%02x", &n); err != nil || n >= 255 {
		return ""
	}
	return fmt.Sprintf("%02x", n+1)
}

// ResolveURLQuery normalizes a user search string into a URL cache key.
func ResolveURLQuery(q string) string {
	return NormalizeURL(q)
}

// ResolveKeywordQuery accepts "keyword", "us|keyword", "us/keyword", or "us keyword".
func ResolveKeywordQuery(q, country string) string {
	q = strings.TrimSpace(q)
	co := strings.TrimSpace(country)
	if co == "" {
		co = "us"
	}
	// Inline country prefix: us|foo or us/foo
	if i := strings.IndexAny(q, "|/"); i > 0 && i <= 3 {
		co = q[:i]
		q = strings.TrimSpace(q[i+1:])
	}
	kw, co := NormalizeKeyword(q, co)
	if kw == "" {
		return ""
	}
	return KeywordKey(kw, co)
}

// ShardFileCount is a cheap diagnostic (max 256).
func (s *Store) ShardFileCount(kind Kind) int {
	if s == nil || !s.Enabled() {
		return 0
	}
	root := filepath.Join(s.cfg.Dir, "urls")
	if kind == KindKeyword {
		root = filepath.Join(s.cfg.Dir, "keywords")
	}
	n := 0
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if strings.HasSuffix(p, ".zst") && len(strings.TrimSuffix(filepath.Base(p), ".zst")) == 2 {
			n++
		}
		return nil
	})
	return n
}
