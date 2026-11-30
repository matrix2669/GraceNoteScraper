package dispatcharr

import (
	"context"
	"crypto/sha256"
	"encoding/json"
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
	rows := make(map[string][]string)
	used := 0
	for _, phase := range [][]impactWireMatch{result.Baseline, result.Proposed} {
		for _, row := range phase {
			if len(rows) >= impactCacheRows || used >= impactCacheBytes {
				break
			}
			if len(row.CacheKey) != 64 {
				continue
			}
			if _, exists := rows[row.CacheKey]; exists {
				continue
			}
			cost := len(row.CacheKey) + 64
			for _, name := range row.Names {
				cost += len(name) + 16
			}
			if cost > impactCacheBytes-used {
				continue
			}
			names := make([]string, len(row.Names))
			copy(names, row.Names) // callers may mutate their result slices.
			rows[row.CacheKey] = names
			used += cost
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation == c.generation && ctx.Err() == nil {
		c.rows = rows
	}
}
