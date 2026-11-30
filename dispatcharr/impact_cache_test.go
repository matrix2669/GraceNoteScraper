package dispatcharr

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestImpactCacheExactInputsAndDuplicatePlacements(t *testing.T) {
	marshal := func(alias string, country string, mask bool) string {
		var excluded []string
		if mask {
			excluded = []string{"US| Fixture Plus HD"}
		}
		b, err := json.Marshal(map[string]any{"categories": map[string]any{
			country + "| Entertainment": []any{
				map[string]any{"name": "Fixture Service", "number": 101},
				map[string]any{"name": "Fixture Service", "number": 202, "aliases": []string{alias}, "excluded_aliases": excluded},
			},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	req := ImpactRequest{Country: "US", Baseline: marshal("Fixture Plus", "US", false), Proposed: marshal("Fixture Bonus", "US", true),
		Streams: []ImpactStream{{Name: "US| Fixture Service HD", GroupName: "US| Entertainment"}, {Name: "US| Fixture Plus HD", GroupName: "US| Entertainment"}, {Name: "US| Fixture Bonus HD", GroupName: "US| Entertainment"}, {Name: "CA| Fixture Plus HD", GroupName: "CA| Entertainment"}}}
	cache := &ImpactCache{}
	assertParity := func() ImpactResult {
		t.Helper()
		fresh, err := CheckSupplementalImpact(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		warm, err := cache.Check(context.Background(), req)
		if err != nil || !reflect.DeepEqual(warm, fresh) {
			t.Fatalf("cached result changed consumer proof: %v\nwant %#v\ngot %#v", err, fresh, warm)
		}
		return warm
	}
	initial := assertParity()
	if len(initial.Baseline) != 2 || initial.Baseline[0].Number != "101" ||
		initial.Baseline[1].Number != "202" || initial.Baseline[1].EntryIndex != 1 {
		t.Fatalf("lost distinct positions: %+v", initial.Baseline)
	}
	generation, rows := cache.snapshot(req.Streams)
	if len(rows) != 3 {
		t.Fatalf("identical effective pooled aliases should share an outcome; got %d cache keys", len(rows))
	}
	if len(initial.Baseline[0].Names) == 0 {
		t.Fatal("fixture does not exercise result mutation")
	}
	initial.Baseline[0].Names[0] = "not shared with cache"
	assertParity()
	req.Proposed = marshal("Fixture Bonus", "CA", false)
	assertParity()
	req.Streams[2].GroupName = "CA| Entertainment"
	assertParity()
	newGeneration, _ := cache.snapshot(req.Streams)
	if newGeneration == generation {
		t.Fatal("changed stream group kept the old generation")
	}
}

func TestImpactCacheBoundsAndStalePublication(t *testing.T) {
	cache := &ImpactCache{}
	one := []ImpactStream{{Name: "one"}}
	two := []ImpactStream{{Name: "two"}}
	old, _ := cache.snapshot(one)
	now, _ := cache.snapshot(two)
	oversize := strings.Repeat("x", impactCacheBytes+1)
	key := strings.Repeat("a", 64)
	safe := strings.Repeat("b", 64)
	value := impactWireResult{Baseline: []impactWireMatch{
		{CacheKey: key, ImpactMatch: ImpactMatch{Names: []string{oversize}}},
		{CacheKey: safe, ImpactMatch: ImpactMatch{Names: []string{"small"}}},
	}}
	cache.remember(context.Background(), old, value)
	if _, rows := cache.snapshot(two); len(rows) != 0 {
		t.Fatal("obsolete inventory wrote into the current cache")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cache.remember(ctx, now, value)
	if _, rows := cache.snapshot(two); len(rows) != 0 {
		t.Fatal("cancelled run wrote a result")
	}
	cache.remember(context.Background(), now, value)
	if _, rows := cache.snapshot(two); len(rows) != 1 || !reflect.DeepEqual(rows[safe], []string{"small"}) {
		t.Fatal("over-budget row not skipped or valid small row missing")
	}
}
