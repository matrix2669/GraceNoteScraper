package lineuparr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestCapturedSourcesPreserveReferenceBytesAndCurrentChoicesWithoutAcquisition(t *testing.T) {
	svc := newTestService(t, `{"package":"Reference","categories":{"Movies":[{"name":"TWO","number":2,"aliases":["Reference Label"]}]}}`, "")
	lineup := testContext("source")
	inputs := []InputChannel{{Key: "two", StationID: "station", Number: "2", CallSign: "TWO"}}
	before, err := svc.Build(context.Background(), lineup, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if before.SourceCapture == nil {
		t.Fatal("source capture missing")
	}
	if err := os.RemoveAll(svc.options.CacheDir); err != nil {
		t.Fatal(err)
	}
	acquired := 0
	svc.options.HTTPClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { acquired++; return nil, errors.New("must not acquire") })}
	after, err := svc.BuildCaptured(context.Background(), lineup, inputs, before.SourceCapture)
	if err != nil {
		t.Fatal(err)
	}
	if acquired != 0 || !reflect.DeepEqual(ExportFromDraft(before), ExportFromDraft(after)) {
		t.Fatal("captured reference/export changed", acquired)
	}
	encoded, _ := json.Marshal(after)
	var decoded Draft
	json.Unmarshal(encoded, &decoded)
	if decoded.SourceCapture != nil {
		t.Fatal("private source bytes serialized")
	}
	included := false
	if err := svc.UpdateChannel("source", "two", ChannelUpdate{Included: &included}); err != nil {
		t.Fatal(err)
	}
	changed, err := svc.BuildCaptured(context.Background(), lineup, inputs, before.SourceCapture)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Channels[0].Included || acquired != 0 {
		t.Fatal("captured replay ignored current choice or acquired source")
	}
	if _, err := svc.BuildCaptured(context.Background(), lineup, inputs, nil); err == nil {
		t.Fatal("absent capture accepted")
	}
}

func TestCachedPresentationSourcesRequireFreshBoundedCopyAndNeverFetch(t *testing.T) {
	svc := newTestService(t, "", "")
	svc.options.CatalogURLs = []string{"https://fixture.example/catalog.json"}
	svc.options.IPTVOrgURL = ""
	calls := 0
	svc.options.HTTPClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("must not fetch")
	})}
	lineup := testContext("source")
	in := []InputChannel{{Key: "two", StationID: "station", Number: "2", CallSign: "TWO"}}
	path := filepath.Join(svc.options.CacheDir, shortHash(svc.options.CatalogURLs[0])+".json")
	data := []byte(`{"package":"Reference","categories":{"Movies":[{"name":"TWO","number":2,"aliases":["Reference Label"]}]}}`)
	if err := writeSourceCache(path, data); err != nil {
		t.Fatal(err)
	}
	build := func(want bool) {
		t.Helper()
		d, err := svc.BuildFromCachedSources(context.Background(), lineup, in)
		if err != nil {
			t.Fatal(err)
		}
		if got := containsFold(d.Channels[0].Aliases, "Reference Label"); got != want || calls != 0 {
			t.Fatalf("alias = %t, wanted %t; fetch attempts = %d", got, want, calls)
		}
	}
	build(true)
	stale := time.Now().Add(-sourceCacheMaxAge - time.Minute)
	if err := os.Chtimes(path, stale, stale); err != nil {
		t.Fatal(err)
	}
	build(false)
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	build(false)
	if err := os.Truncate(path, maxSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	build(false)
}
