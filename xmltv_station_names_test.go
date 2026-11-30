package main

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/daniel-widrick/GraceNoteScraper/appconfig"
	"github.com/daniel-widrick/GraceNoteScraper/guide"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
	"github.com/daniel-widrick/GraceNoteScraper/web"
)

func TestXMLTVWritesEditorStationNamesWithoutChangingGuideIdentity(t *testing.T) {
	t.Chdir(t.TempDir())
	st, err := builder.LoadStateStore("lineuparr-state.json")
	if err != nil {
		t.Fatal(err)
	}
	names := &lineuparrServer{builder: builder.NewService(st, builder.ServiceOptions{
		// Captured local evidence must not fetch this URL.
		CatalogURLs: []string{"http://127.0.0.1:0/not-used"},
	})}
	cfg := appconfig.Config{}
	cfg.Gracenote.Country = "USA"
	cfg.Gracenote.LineupID = "USA-FIXTURE"
	channels := []guide.Channel{
		guide.ConvertChannel(web.JSONChannel{ID: "provider-row", ChannelID: "66880", ChannelNo: "777", CallSign: "FSCPLHD"}),
		guide.ConvertChannel(web.JSONChannel{ID: "local-row", ChannelID: "local", ChannelNo: "2.2", CallSign: "WABC-DT2", AffiliateName: "INDEPENDENT"}),
	}
	g := &guide.TVGuide{
		Channels:       channels,
		LineupChannels: append([]guide.Channel(nil), channels...),
		Programs:       []guide.Program{{Channel: "66880", Title: "Fixture"}},
	}
	fingerprint := cfg.Fingerprint()
	rendered := names.xmltvStationNames(context.Background(), g, cfg)
	if err := persistGuideFiles(g, fingerprint, rendered); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("xmlguide.xmltv")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Channels []struct {
			ID    string   `xml:"id,attr"`
			Names []string `xml:"display-name"`
		} `xml:"channel"`
		Programs []struct {
			Channel string `xml:"channel,attr"`
		} `xml:"programme"`
	}
	if err := xml.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Channels) != 2 || out.Channels[0].ID != "66880" || len(out.Channels[0].Names) < 2 || len(out.Channels[1].Names) < 1 ||
		!reflect.DeepEqual(out.Channels[0].Names[:2], []string{"Fox Soccer Plus", "777 FSCPLHD"}) ||
		out.Channels[1].ID != "local" || out.Channels[1].Names[0] != "2.2 WABC-DT2" ||
		len(out.Programs) != 1 || out.Programs[0].Channel != "66880" {
		t.Fatalf("unexpected rendered XMLTV: %+v", out)
	}
	state := &GuideState{}
	state.UpdateForSource(g, fingerprint)
	response := httptest.NewRecorder()
	handleXMLTV(state)(response, httptest.NewRequest(http.MethodGet, "/xmlguide.xmltv", nil))
	if response.Code != http.StatusOK || !slices.Equal(response.Body.Bytes(), b) {
		t.Fatalf("XMLTV HTTP route did not serve the rendered bytes: %d", response.Code)
	}
	if g.Channels[0].DisplayNames[0].Name != "777 FSCPLHD" || g.LineupChannels[0].DisplayNames[0].Name != "777 FSCPLHD" {
		t.Fatal("projection changed the guide/lineup model")
	}
	cache := loadGuideCache(fingerprint)
	if cache.Status != guideCacheReady || cache.Guide.Channels[0].DisplayNames[0].Name != "777 FSCPLHD" {
		t.Fatal("projection leaked into the raw guide cache")
	}
	if _, err := os.Stat("lineuparr-state.json"); !os.IsNotExist(err) {
		t.Fatalf("XMLTV presentation persisted builder state: %v", err)
	}
}

func TestXMLTVEditorNameEscapesTextAndOnlyChangesMatchingPlacement(t *testing.T) {
	a := guide.Channel{ID: " same ", ChannelNo: "7 ", CallSign: " NEWSHD ", DisplayNames: []guide.DisplayName{{Name: "7 NEWSHD"}}}
	b := guide.Channel{ID: "other", ChannelNo: "7", CallSign: "NEWSHD", DisplayNames: []guide.DisplayName{{Name: "7 NEWSHD"}}}
	g := &guide.TVGuide{Channels: []guide.Channel{a, b}}
	draft := []builder.DraftChannel{{StationID: "same", Number: "7", CallSign: "NEWSHD", Name: "News & <More> (NY)"}}
	out := guideWithEditorStationNames(g, draft)
	if got := out.Channels[0].DisplayNames[0].Name; got != "News &amp; &lt;More&gt; (NY)" {
		t.Fatalf("escaped descriptive guide label: %q", got)
	}
	if out.Channels[1].DisplayNames[0].Name != "7 NEWSHD" {
		t.Fatal("unrelated station inherited label")
	}
	draft = append(draft, builder.DraftChannel{StationID: "same", Number: "7", CallSign: "NEWSHD", Name: "Unresolved replacement"})
	if out := guideWithEditorStationNames(g, draft); out.Channels[0].DisplayNames[0].Name != "7 NEWSHD" {
		t.Fatal("conflicting placements must keep prior guide label")
	}
}

func TestXMLTVKeepsLegacyLabelWhenEditorOnlyHasWeakFallback(t *testing.T) {
	guideRow := guide.Channel{ID: "1", ChannelNo: "7", DisplayNames: []guide.DisplayName{{Name: "7"}}}
	g := &guide.TVGuide{Channels: []guide.Channel{guideRow}}
	for _, c := range []builder.DraftChannel{
		{StationID: "1", Number: "7", Affiliate: "INDEPENDENT"},
		{StationID: "1", Number: "7", Name: "Example Affiliate", Affiliate: "Example Affiliate", NameSource: "gracenote", NameMethod: "safe affiliate name"},
		{StationID: "1", Number: "7", Name: "Channel 7", NameSource: "gracenote", NameMethod: "generated fallback"},
	} {
		if editor := reviewDisplayName(c); editor == "" {
			t.Fatal("editor fallback must remain available")
		}
		got := guideWithEditorStationNames(g, []builder.DraftChannel{c})
		if !reflect.DeepEqual(got.Channels[0].DisplayNames, guideRow.DisplayNames) {
			t.Fatalf("weak editor fallback replaced legacy XMLTV label: %+v", c)
		}
	}
}
