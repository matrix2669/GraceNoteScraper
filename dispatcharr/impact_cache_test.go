package dispatcharr

import (
	"context"
	"encoding/json"
	"fmt"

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

func TestImpactCacheRetainsEarlierPassForSameInventory(t *testing.T) {
	cache := &ImpactCache{}
	streams := []ImpactStream{{Name: "same stream inventory"}}
	gen, _ := cache.snapshot(streams)
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	result := func(key string, names []string) impactWireResult {
		return impactWireResult{Baseline: []impactWireMatch{{CacheKey: key, ImpactMatch: ImpactMatch{Names: names}}}}
	}
	cache.remember(context.Background(), gen, result(first, []string{"first phase"}))
	_, before := cache.snapshot(streams)
	cache.remember(context.Background(), gen, result(second, []string{"second phase"}))
	_, after := cache.snapshot(streams)
	if len(after) != 2 || !reflect.DeepEqual(after[first], []string{"first phase"}) || !reflect.DeepEqual(after[second], []string{"second phase"}) {
		t.Fatalf("later phase evicted useful exact results for unchanged streams: %v", after)
	}
	if len(before) != 1 || before[second] != nil {
		t.Fatal("published cache map was mutated in place")
	}
}

func TestImpactCacheKeepsNewestRowsWithinLimit(t *testing.T) {
	cache := &ImpactCache{}
	streams := []ImpactStream{{Name: "fixture"}}
	gen, _ := cache.snapshot(streams)
	old := make([]impactWireMatch, impactCacheRows)
	for i := range old {
		old[i] = impactWireMatch{CacheKey: fmt.Sprintf("%064x", i)}
	}
	cache.remember(context.Background(), gen, impactWireResult{Baseline: old})
	newest := strings.Repeat("f", 64)
	cache.remember(context.Background(), gen, impactWireResult{Proposed: []impactWireMatch{{CacheKey: newest}}})
	_, rows := cache.snapshot(streams)
	if _, ok := rows[newest]; !ok || len(rows) != impactCacheRows {
		t.Fatalf("newest row missing or wrong limit: len=%d newest=%t", len(rows), ok)
	}
}

func TestImpactCacheAlternatingRunnerRequests(t *testing.T) {
	ctx := context.Background()
	streams := []ImpactStream{{Name: "US| Example One HD", GroupName: "US| News"}, {Name: "US| Example Two HD", GroupName: "US| News"}}
	request := func(name string) ImpactRequest {
		lineup := fmt.Sprintf(`{"categories":{"US| News":[{"name":%q,"number":101}]}}`, name)
		return ImpactRequest{Country: "US", Streams: streams, Baseline: lineup, Proposed: lineup}
	}
	cache := &ImpactCache{}
	a, b := request("Example One"), request("Example Two")
	want, err := CheckSupplementalImpact(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []ImpactRequest{a, b} {
		if _, err = cache.Check(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	_, rows := cache.snapshot(streams)
	if len(rows) != 2 {
		t.Fatalf("expected two reusable real runner row results, got %d", len(rows))
	}
	got, err := cache.Check(ctx, a)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("cached return to original inputs changed the proof: %v %+v %+v", err, got, want)
	}
}
