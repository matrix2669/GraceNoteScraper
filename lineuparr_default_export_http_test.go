package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/daniel-widrick/GraceNoteScraper/guide"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

func TestLineuparrUntouchedEditorDefaultReachesPublishedExport(t *testing.T) {
	s := newLineuparrTestServer(t, true)
	s.exportDir = t.TempDir()
	cfg, _, _ := s.store.Get()
	path := publishLineuparrForTest(t, s)
	before := readLineuparrExport(s, http.MethodGet, path).Body.String()
	s.state.UpdateForSource(&guide.TVGuide{LineupChannels: []guide.Channel{
		{ID: "66880", PlacementID: "fox", ChannelNo: "621", CallSign: "FSCPLHD"},
		{ID: "58533", PlacementID: "showtime-east", ChannelNo: "869", CallSign: "SHO2HD"},
		{ID: "60953", PlacementID: "showtime-west", ChannelNo: "870", CallSign: "SHO2PHD"},
	}}, cfg.Fingerprint())
	w := httptest.NewRecorder()
	s.handleDraft(w, httptest.NewRequest(http.MethodGet, "/api/lineuparr/draft", nil))
	var d builder.Draft
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &d) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	expected := map[string]string{"fox": "Fox Soccer Plus", "showtime-east": "Showtime 2", "showtime-west": "Showtime 2 West"}
	raw := map[string]string{}
	for _, c := range d.Channels {
		if c.Name != c.CallSign || c.CustomName != "" || c.DefaultExportName != expected[c.ID] || c.EffectiveExportName != expected[c.ID] {
			t.Fatalf("wrong editor field: %+v", c)
		}
		raw[expected[c.ID]] = c.CallSign
	}
	if got := readLineuparrExport(s, http.MethodGet, path).Body.String(); got != before {
		t.Fatal("editor draft rewrote published file without Generate")
	}
	publishLineuparrForTest(t, s)
	got := readLineuparrExport(s, http.MethodGet, path).Body.String()
	if got == before {
		t.Fatal("Generate did not publish the effective names")
	}
	var e builder.ExportFile
	if err := json.Unmarshal([]byte(got), &e); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, cat := range e.Categories {
		for _, row := range cat {
			call, ok := raw[row.Name]
			if !ok {
				t.Fatalf("wrong published name: %s", row.Name)
			}
			if !slices.ContainsFunc(row.Aliases, func(v string) bool { return strings.EqualFold(v, call) }) {
				t.Fatalf("raw alias missing: %+v", row)
			}
			found[row.Name] = true
		}
	}
	if len(found) != 3 {
		t.Fatalf("expected all effective names in output: %+v", found)
	}
}
