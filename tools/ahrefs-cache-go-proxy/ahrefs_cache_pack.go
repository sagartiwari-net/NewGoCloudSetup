package main

// Strong compression for the report cache, in the background.
//
//   1. column layout: a list of objects with the same keys is stored as one list per key, so names are
//      written once and similar values sit together (byte-exact reversible, checked for every record);
//   2. Brotli at the highest level.
//
// The smallest verified result wins (column+Brotli or Brotli alone). Records carry a 4-byte mark; older
// zstd records stay readable. Until a record is written it is served from memory, so users never wait.
// AHREFS_CACHE_PACK=0 goes back to the fast zstd only.

import (
	"bytes"
	"errors"
	"io"
	"log"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/andybalholm/brotli"
)

var (
	acMarkBrotli = []byte("TMB1")
	acMarkColumn = []byte("TMC1")
)

const acColumnByte = 0x01 // never present in valid compact JSON

// ── column layout ───────────────────────────────────────────────────────────

type acNode struct {
	kind byte // 'r' raw scalar, 'a' array, 'o' object
	raw  []byte
	keys [][]byte
	kids []*acNode
}

var errAcJSON = errors.New("not plain compact JSON")

type acParser struct {
	b     []byte
	i     int
	depth int
	cells int
}

func (p *acParser) str() ([]byte, error) {
	start := p.i
	for p.i++; p.i < len(p.b); p.i++ {
		switch c := p.b[p.i]; {
		case c == '\\':
			p.i++
		case c == '"':
			p.i++
			return p.b[start:p.i], nil
		case c < 0x20:
			return nil, errAcJSON
		}
	}
	return nil, errAcJSON
}

func (p *acParser) next(c byte) bool {
	if p.i < len(p.b) && p.b[p.i] == c {
		p.i++
		return true
	}
	return false
}

// value parses one value; packed=true also accepts the column form.
func (p *acParser) value(packed bool) (*acNode, error) {
	if p.i >= len(p.b) || p.depth > 200 {
		return nil, errAcJSON
	}
	p.depth++
	defer func() { p.depth-- }()
	switch c := p.b[p.i]; {
	case c == '"':
		s, err := p.str()
		return &acNode{kind: 'r', raw: s}, err
	case c == '[':
		p.i++
		n := &acNode{kind: 'a'}
		if p.next(']') {
			return n, nil
		}
		for {
			v, err := p.value(packed)
			if err != nil {
				return nil, err
			}
			n.kids = append(n.kids, v)
			if p.next(']') {
				return n, nil
			}
			if !p.next(',') {
				return nil, errAcJSON
			}
		}
	case c == '{':
		p.i++
		n := &acNode{kind: 'o'}
		if p.next('}') {
			return n, nil
		}
		for {
			if p.i >= len(p.b) || p.b[p.i] != '"' {
				return nil, errAcJSON
			}
			k, err := p.str()
			if err != nil || !p.next(':') {
				return nil, errAcJSON
			}
			v, err := p.value(packed)
			if err != nil {
				return nil, err
			}
			n.keys, n.kids = append(n.keys, k), append(n.kids, v)
			if p.next('}') {
				return n, nil
			}
			if !p.next(',') {
				return nil, errAcJSON
			}
		}
	case c == acColumnByte && packed:
		p.i++
		cols, err := p.value(packed)
		if err != nil || cols.kind != 'o' || len(cols.kids) == 0 || cols.kids[0].kind != 'a' {
			return nil, errAcJSON
		}
		rows := len(cols.kids[0].kids)
		for _, col := range cols.kids {
			if col.kind != 'a' || len(col.kids) != rows {
				return nil, errAcJSON
			}
		}
		// guard against a damaged record asking for a huge table
		if p.cells += rows * len(cols.kids); p.cells > acMaxBody {
			return nil, errAcJSON
		}
		n := &acNode{kind: 'a', kids: make([]*acNode, rows)}
		for r := range n.kids {
			o := &acNode{kind: 'o', keys: cols.keys, kids: make([]*acNode, len(cols.kids))}
			for c, col := range cols.kids {
				o.kids[c] = col.kids[r]
			}
			n.kids[r] = o
		}
		return n, nil
	case c == '-' || (c >= '0' && c <= '9') || c == 't' || c == 'f' || c == 'n':
		start := p.i
		for p.i < len(p.b) {
			d := p.b[p.i]
			if d == ',' || d == ']' || d == '}' {
				break
			}
			if d <= 0x20 {
				return nil, errAcJSON
			}
			p.i++
		}
		return &acNode{kind: 'r', raw: p.b[start:p.i]}, nil
	}
	return nil, errAcJSON
}

func acSameKeys(rows []*acNode) bool {
	if len(rows) < 2 || rows[0].kind != 'o' || len(rows[0].keys) == 0 {
		return false
	}
	for _, r := range rows[1:] {
		if r.kind != 'o' || len(r.keys) != len(rows[0].keys) {
			return false
		}
		for i, k := range r.keys {
			if !bytes.Equal(k, rows[0].keys[i]) {
				return false
			}
		}
	}
	return true
}

func acWrite(out *bytes.Buffer, n *acNode, columns bool) {
	switch n.kind {
	case 'r':
		out.Write(n.raw)
	case 'a':
		if columns && acSameKeys(n.kids) {
			out.WriteByte(acColumnByte)
			out.WriteByte('{')
			for c, k := range n.kids[0].keys {
				if c > 0 {
					out.WriteByte(',')
				}
				out.Write(k)
				out.WriteByte(':')
				col := &acNode{kind: 'a', kids: make([]*acNode, len(n.kids))}
				for r, row := range n.kids {
					col.kids[r] = row.kids[c]
				}
				acWrite(out, col, columns)
			}
			out.WriteByte('}')
			return
		}
		out.WriteByte('[')
		for i, v := range n.kids {
			if i > 0 {
				out.WriteByte(',')
			}
			acWrite(out, v, columns)
		}
		out.WriteByte(']')
	case 'o':
		out.WriteByte('{')
		for i, v := range n.kids {
			if i > 0 {
				out.WriteByte(',')
			}
			out.Write(n.keys[i])
			out.WriteByte(':')
			acWrite(out, v, columns)
		}
		out.WriteByte('}')
	}
}

func acTransform(in []byte, toColumns bool) ([]byte, error) {
	p := &acParser{b: in}
	n, err := p.value(!toColumns)
	if err != nil || p.i != len(in) {
		return nil, errAcJSON
	}
	var out bytes.Buffer
	out.Grow(len(in))
	acWrite(&out, n, toColumns)
	return out.Bytes(), nil
}

// ── pack / unpack ───────────────────────────────────────────────────────────

func acBrotli(mark, data []byte) []byte {
	var buf bytes.Buffer
	buf.Write(mark)
	w := brotli.NewWriterOptions(&buf, brotli.WriterOptions{Quality: brotli.BestCompression, LGWin: 24})
	w.Write(data)
	w.Close()
	return buf.Bytes()
}

func acUnbrotli(data []byte) ([]byte, error) {
	out, err := io.ReadAll(io.LimitReader(brotli.NewReader(bytes.NewReader(data)), 2*acMaxBody+1))
	if err == nil && len(out) > 2*acMaxBody {
		err = errors.New("record too large")
	}
	return out, err
}

// acPack returns the smallest stored form that gives the body back byte for byte.
func (c *acCache) acPack(body []byte) []byte {
	best := c.enc.EncodeAll(body, nil)
	try := func(p []byte) {
		if len(p) < len(best) {
			if back, err := c.acUnpack(p); err == nil && bytes.Equal(back, body) {
				best = p
			}
		}
	}
	if col, err := acTransform(body, true); err == nil && bytes.IndexByte(col, acColumnByte) >= 0 {
		try(acBrotli(acMarkColumn, col))
	}
	try(acBrotli(acMarkBrotli, body))
	return best
}

func (c *acCache) acUnpack(stored []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(stored, acMarkBrotli):
		return acUnbrotli(stored[4:])
	case bytes.HasPrefix(stored, acMarkColumn):
		col, err := acUnbrotli(stored[4:])
		if err != nil {
			return nil, err
		}
		return acTransform(col, false)
	}
	return c.dec.DecodeAll(stored, nil)
}

// ── background writer ───────────────────────────────────────────────────────

type acPending struct {
	cs      *acClassStore
	k       acKey
	ctype   string
	body    []byte
	created uint32
}

const acPendingMax = 128 << 20 // bytes waiting to be packed

func (c *acCache) startPacker() {
	if os.Getenv("AHREFS_CACHE_PACK") == "0" {
		return
	}
	workers := runtime.NumCPU() / 4
	if workers < 1 {
		workers = 1
	}
	if workers > 4 {
		workers = 4
	}
	c.pending = map[acKey]*acPending{}
	c.jobs = make(chan *acPending, 512)
	for i := 0; i < workers; i++ {
		go func() {
			for it := range c.jobs {
				c.packOne(it)
			}
		}()
	}
}

// queue hands a record to the packer; false = no room, the caller writes it the fast way.
func (c *acCache) queue(it *acPending) bool {
	if c.jobs == nil {
		return false
	}
	c.pendMu.Lock()
	defer c.pendMu.Unlock()
	if old := c.pending[it.k]; old != nil {
		c.pendB -= len(old.body)
		delete(c.pending, it.k) // the worker holding the old one will skip it
	}
	if c.pendB+len(it.body) > acPendingMax {
		return false
	}
	select {
	case c.jobs <- it:
		c.pending[it.k] = it
		c.pendB += len(it.body)
		return true
	default:
		return false
	}
}

func (c *acCache) waiting(k acKey) *acPending {
	c.pendMu.Lock()
	defer c.pendMu.Unlock()
	return c.pending[k]
}

func (c *acCache) packOne(it *acPending) {
	if c.waiting(it.k) != it {
		return
	}
	comp := c.acPack(it.body)
	c.pendMu.Lock()
	defer c.pendMu.Unlock()
	if c.pending[it.k] != it {
		return // replaced meanwhile
	}
	c.write(it, comp)
	delete(c.pending, it.k)
	c.pendB -= len(it.body)
}

func (c *acCache) write(it *acPending, comp []byte) {
	cs := it.cs
	cs.mu.Lock()
	cs.evictLocked(int64(len(comp)) + 64)
	err := cs.appendLocked(it.k, it.ctype, comp, uint32(len(it.body)), it.created, acSignedExpiry(it.body), 0)
	cs.mu.Unlock()
	if err != nil {
		log.Printf("[CACHE] put %s: %v", cs.name, err)
		return
	}
	atomic.AddInt64(&cs.stores, 1)
}

// flush waits until nothing is waiting to be written (tests).
func (c *acCache) flush() {
	for {
		c.pendMu.Lock()
		n := len(c.pending)
		c.pendMu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}
