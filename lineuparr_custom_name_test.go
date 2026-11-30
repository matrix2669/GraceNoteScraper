package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/daniel-widrick/GraceNoteScraper/guide"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
	"github.com/daniel-widrick/GraceNoteScraper/web"
)

func TestLineuparrCustomNamesSaveExportResetAndScope(t *testing.T) {
	server := newLineuparrTestServer(t, true)
	cfg, _, _ := server.store.Get()
	rows := []guide.Channel{
		{ID: "100", PlacementID: "1001", ChannelNo: "2", CallSign: "TWO"},
		{ID: "101", PlacementID: "1002", ChannelNo: "3", CallSign: "THREE"},
	}
	server.state.UpdateForSource(&guide.TVGuide{LineupChannels: rows}, cfg.Fingerprint())
	readDraft := func() builder.Draft {
		t.Helper()
		w := httptest.NewRecorder()
		server.handleDraft(w, httptest.NewRequest(http.MethodGet, "/api/lineuparr/draft", nil))
		var draft builder.Draft
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &draft) != nil {
			t.Fatalf("draft: %d %s", w.Code, w.Body.String())
		}
		return draft
	}
	post := func(id, fingerprint, name string, want int) {
		t.Helper()
		row := rows[0]
		if id == rows[1].PlacementID {
			row = rows[1]
		}
		identity := builder.NewChannelNameIdentity(row.ID, row.PlacementID, row.ChannelNo, row.CallSign)
		encoded, _ := json.Marshal(identity)
		r := httptest.NewRequest(http.MethodPost, "/api/lineuparr/channel",
			strings.NewReader(fmt.Sprintf(`{"channelId":%q,"sourceFingerprint":%q,"customName":%q,"customNameIdentity":%s}`, id, fingerprint, name, encoded)))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.handleChannel(w, r)
		if w.Code != want {
			t.Fatalf("save %q: got %d want %d: %s", name, w.Code, want, w.Body.String())
		}
	}
	readExport := func() []builder.ExportChannel {
		t.Helper()
		w := httptest.NewRecorder()
		server.handleExport(w, httptest.NewRequest(http.MethodGet, "/api/lineuparr/export", nil))
		var out builder.ExportFile
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("export: %d %s", w.Code, w.Body.String())
		}
		return out.Categories["Uncategorized"]
	}
	before := readDraft()
	oldJSON := readExport()
	inputToken, stateToken := server.builder.ReviewInputToken(), server.builder.ReviewStateToken()
	resetToken := server.builder.BuilderResetToken()
	post("1001", cfg.Fingerprint(), "  Manual Two  ", http.StatusOK)
	if server.builder.ReviewInputToken() != inputToken || server.builder.ReviewStateToken() != stateToken || resetToken == server.builder.BuilderResetToken() {
		t.Fatal("name-only edit interfered with matcher proof tokens or was omitted from reset token")
	}
	draft := readDraft()
	out := readExport()
	oldTargets, _ := dispatcharrSnapshotChannels(&before)
	newTargets, _ := dispatcharrSnapshotChannels(&draft)
	if !reflect.DeepEqual(oldTargets, newTargets) ||
		!reflect.DeepEqual(builder.ExportFromDraft(&before).Categories, builder.ExportFromDraft(&draft).Categories) {
		t.Fatal("manual export name edited a target or canonical proof used for stream matching")
	}
	if draft.CustomizationSignature == before.CustomizationSignature || draft.ExportSignatures.Aliases == before.ExportSignatures.Aliases {
		t.Fatal("customization and export freshness not changed by saved label")
	}
	if len(out) != 2 || draft.Channels[0].CustomName != "Manual Two" || draft.Channels[0].Name != "TWO" ||
		out[0].Name != "Manual Two" || !slices.Contains(out[0].Aliases, "TWO") ||
		!reflect.DeepEqual(out[0].Number, oldJSON[0].Number) || !reflect.DeepEqual(out[0].EPGIDs, oldJSON[0].EPGIDs) {
		t.Fatalf("unexpected custom naming projection: %+v %+v", draft.Channels[0], out)
	}
	post("1002", cfg.Fingerprint(), "manual   two", http.StatusBadRequest)
	post("1002", cfg.Fingerprint(), "TWO", http.StatusBadRequest)
	post("1001", cfg.Fingerprint(), "Line\nBreak", http.StatusBadRequest)
	post("1001", cfg.Fingerprint(), "", http.StatusOK)
	if got := readExport(); !reflect.DeepEqual(got, oldJSON) {
		t.Fatalf("reset differs from original export: %+v", got)
	}
	post("1001", cfg.Fingerprint(), "Manual Two", http.StatusOK)
	recycled := append([]guide.Channel(nil), rows...)
	recycled[0].ID, recycled[0].CallSign = "recycled", "OTHER"
	server.state.UpdateForSource(&guide.TVGuide{LineupChannels: recycled}, cfg.Fingerprint())
	post("1001", cfg.Fingerprint(), "Wrong Station", http.StatusConflict)
	if got := readExport()[0].Name; got != "OTHER" {
		t.Fatalf("saved override applied to recycled placement ID: %q", got)
	}
	next := cfg
	next.Gracenote.LineupID = "USA-OTHER"
	if err := server.store.Save(next); err != nil {
		t.Fatal(err)
	}
	server.state.UpdateForSource(&guide.TVGuide{LineupChannels: rows}, next.Fingerprint())
	post("1001", cfg.Fingerprint(), "Stale Edit", http.StatusConflict)
	if got := readExport(); !reflect.DeepEqual(got, oldJSON) {
		t.Fatalf("old customization leaked across source: %+v", got)
	}
}

func TestLineuparrShowtimePresentationDistinguishesAttestedWestFeeds(t *testing.T) {
	tests := []struct{ station, number, call, value, label string }{
		{"58533", "869", "SHO2HD", "Showtime 2", "Showtime 2"},
		{"60953", "870", "SHO2PHD", "Showtime 2", "Showtime 2 West"},
		{"60947", "873", "SHOWXHD", "Showtime Extreme", "Showtime Extreme"},
		{"60945", "874", "SHWXPHD", "Showtime Extreme", "Showtime Extreme West"},
		{"different", "874", "SHWXPHD", "", "874 SHWXPHD"},
		{"60945", "875", "WRONGPHD", "", "875 WRONGPHD"},
	}
	server := newLineuparrTestServer(t, true)
	cfg, _, _ := server.store.Get()
	var g guide.TVGuide
	for _, x := range tests {
		g.Channels = append(g.Channels, guide.ConvertChannel(web.JSONChannel{
			ID: x.number + "-row", ChannelID: x.station, ChannelNo: x.number, CallSign: x.call,
		}))
	}
	g.LineupChannels = g.Channels
	out := server.xmltvStationNames(t.Context(), &g, cfg)
	for i, x := range tests {
		c := out.Channels[i]
		if c.ID != x.station || c.DisplayNames[0].Name != x.label {
			t.Fatalf("wrong feed output for %s: %+v", x.call, c)
		}
		in := []builder.InputChannel{lineupInput(g.Channels[i])}
		builder.ApplyVerifiedStationCatalogs(in)
		if x.value != "" && (len(in[0].SupplementalEvidence) != 1 || in[0].SupplementalEvidence[0].Value != x.value) {
			t.Fatalf("West presentation changed supplemental retrieval terms: %+v", in[0].SupplementalEvidence)
		}
	}
}

func TestLineuparrCustomNameRequestFromBeforeResetIsRejected(t *testing.T) {
	server := newLineuparrTestServer(t, true)
	cfg, _, _ := server.store.Get()
	server.state.UpdateForSource(&guide.TVGuide{LineupChannels: []guide.Channel{
		{ID: "100", PlacementID: "1001", ChannelNo: "2", CallSign: "TWO"},
	}}, cfg.Fingerprint())
	send := func(generation string) int {
		w := httptest.NewRecorder()
		body := fmt.Sprintf(`{"channelId":"1001","sourceFingerprint":%q,"customName":"Manual Two","customNameIdentity":{"stationId":"100","placementId":"1001","number":"2","callSign":"TWO"}}`, cfg.Fingerprint())
		r := httptest.NewRequest(http.MethodPost, "/api/lineuparr/channel", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Builder-Generation", generation)
		server.guardBuilder(server.handleChannel)(w, r)
		return w.Code
	}
	if code := send("0"); code != http.StatusOK {
		t.Fatalf("initial saved rename returned %d", code)
	}
	backup, err := server.builder.ResetBuilder(cfg.Fingerprint(), server.builder.BuilderResetToken(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if code := send("0"); code != http.StatusConflict {
		t.Fatalf("pre-reset custom name write returned %d", code)
	}
	readName := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		server.handleDraft(w, httptest.NewRequest(http.MethodGet, "/api/lineuparr/draft", nil))
		var d builder.Draft
		if err := json.Unmarshal(w.Body.Bytes(), &d); w.Code != http.StatusOK || err != nil {
			t.Fatalf("draft after reset %d %v", w.Code, err)
		}
		return d.Channels[0].CustomName
	}
	if got := readName(); got != "" {
		t.Fatalf("global reset retained name: %q", got)
	}
	if _, err := server.builder.ResetBuilder(cfg.Fingerprint(), server.builder.BuilderResetToken(), backup, false); err != nil {
		t.Fatalf("rename-only backup was not restorable: %v", err)
	}
	if got := readName(); got != "Manual Two" {
		t.Fatalf("backup lost custom name: %q", got)
	}
}
