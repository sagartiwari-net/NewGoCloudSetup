package main

// The Bar domain store has one owner: the Bar API. When AHREFS_BARSTORE_URL is set the proxy reads and writes
// through it (POST /internal/store/get|put), so Bar and Batch share one corpus. Without it (local tests) the
// proxy opens its own private folder. If Bar is down, reads are misses and writes are dropped.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	filecache "ahrefs-proxy/barstore"
)

type baStorage interface {
	Get(kind filecache.Kind, key string) (*filecache.Record, bool, error)
	Put(kind filecache.Kind, key string, compact []byte, source string) error
}

type baRemote struct {
	base, secret string
	client       *http.Client
	downUntil    atomic.Int64 // unix nanos: skip calls for a moment after Bar did not answer
}

func newBaRemote(base, secret string) *baRemote {
	return &baRemote{base: strings.TrimRight(base, "/"), secret: secret, client: &http.Client{Timeout: 2 * time.Second}}
}

func (b *baRemote) post(path string, in any) (*http.Response, error) {
	if time.Now().UnixNano() < b.downUntil.Load() {
		return nil, fmt.Errorf("shared store unavailable")
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, b.base+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Store-Secret", b.secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		b.downUntil.Store(time.Now().Add(10 * time.Second).UnixNano())
		log.Printf("[SHARED-STORE] Bar not reachable: %v", err)
		return nil, err
	}
	if resp.StatusCode >= 300 {
		resp.Body.Close()
		log.Printf("[SHARED-STORE] %s answered %d (check AHREFS_BAR_STORE_SECRET)", path, resp.StatusCode)
		return nil, fmt.Errorf("shared store status %d", resp.StatusCode)
	}
	return resp, nil
}

func (b *baRemote) Get(kind filecache.Kind, key string) (*filecache.Record, bool, error) {
	resp, err := b.post("/internal/store/get", map[string]any{"kind": kind, "key": key})
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	var out struct {
		Found  bool              `json:"found"`
		Record *filecache.Record `json:"record"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, false, err
	}
	return out.Record, out.Found && out.Record != nil, nil
}

func (b *baRemote) Put(kind filecache.Kind, key string, compact []byte, source string) error {
	resp, err := b.post("/internal/store/put", map[string]any{"kind": kind, "key": key, "payload": json.RawMessage(compact), "source": source})
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
