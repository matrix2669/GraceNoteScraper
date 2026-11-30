package dispatcharr

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sort"
	"sync"
)

// ImpactCache retains exact row outputs for one captured stream inventory in
// this server instance. It never admits a review, writes state, or stores
// anything on disk. Replacing the inventory fences late results.
type ImpactCache struct {
	mu         sync.Mutex
	inventory  [sha256.Size]byte
	generation uint64
	rows       map[string][]string // immutable after publication
}

const (
	impactCacheRows  = 2048
	impactCacheBytes = 8 << 20 // estimated storage, including per-name overhead
)

type impactWireRequest struct {
	ImpactRequest
	RowCache   map[string][]string `json:"rowCache,omitempty"`
	ReturnKeys bool                `json:"returnKeys,omitempty"`
}

type impactWireMatch struct {
	ImpactMatch
	CacheKey string `json:"cacheKey"`
}

type impactWireResult struct {
	Baseline []impactWireMatch `json:"baseline"`
	Proposed []impactWireMatch `json:"proposed"`
	Revision string            `json:"revision"`
}

func impactMatches(wire []impactWireMatch) []ImpactMatch {
	if wire == nil {
		return nil
	}
	out := make([]ImpactMatch, len(wire))
	for i, row := range wire {
		out[i] = row.ImpactMatch
	}
	return out
}

func (c *ImpactCache) Check(ctx context.Context, request ImpactRequest) (ImpactResult, error) {
	return checkSupplementalImpact(ctx, request, c)
}

func (c *ImpactCache) snapshot(streams []ImpactStream) (uint64, map[string][]string) {
	if c == nil {
		return 0, nil
	}
	// Preserve stream order and raw group labels: they can affect how the
	// unchanged consumer resolves multiple country tags for a stream name.
	data, _ := json.Marshal(streams) // ImpactStream contains only strings.
	key := sha256.Sum256(data)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation == 0 || key != c.inventory {
		c.inventory = key
		c.generation++
		c.rows = nil
	}
	return c.generation, c.rows
}

func (c *ImpactCache) remember(ctx context.Context, generation uint64, result impactWireResult) {
	if c == nil || ctx.Err() != nil {
		return
	}
	// New rows take priority. Preserve useful exact rows from earlier passes
	// against the same inventory rather than discarding the entire last map.
	rows := make(map[string][]string)
	used := 0
	add := func(key string, names []string, clone bool) {
		if len(key) != 64 || len(rows) >= impactCacheRows || used >= impactCacheBytes {
			return
		}
		if _, exists := rows[key]; exists {
			return
		}
		cost := len(key) + 64
		for _, name := range names {
			cost += len(name) + 16
			if cost > impactCacheBytes-used {
				return
			}
		}
		if clone {
			// The result is returned to callers, so the cache needs its own slice.
			names = append(make([]string, 0, len(names)), names...)
		}
		rows[key] = names
		used += cost
	}
	for _, phase := range [][]impactWireMatch{result.Baseline, result.Proposed} {
		for _, row := range phase {
			add(row.CacheKey, row.Names, true)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation != c.generation || ctx.Err() != nil {
		return
	}
	keys := make([]string, 0, len(c.rows))
	for key := range c.rows {
		keys = append(keys, key)
	}
	sort.Strings(keys) // deterministic retention at the budget boundary
	for _, key := range keys {
		add(key, c.rows[key], false) // previous published slices are immutable
	}
	c.rows = rows
}
