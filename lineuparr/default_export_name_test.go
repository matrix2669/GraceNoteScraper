package lineuparr

import (
	"reflect"
	"slices"
	"testing"
)

func TestDefaultExportNameMatchesEditorAndRetainsRawIdentity(t *testing.T) {
	d := &Draft{Channels: []DraftChannel{
		{ID: "military", StationID: "48999", PlacementID: "126-row", Number: "126", Name: "MILH", CallSign: "MILH", Included: true,
			AliasEvidence: []AliasEvidence{{Value: "Military History", Sources: []string{"broadstar"}, Methods: []string{"exact station id"}}},
			EPGIDs:        []string{"48999"}, ExcludedAliases: []string{"An Excluded Feed"}},
		{ID: "fox", StationID: "111", Name: "FSCPLHD", CallSign: "FSCPLHD", Included: true, SupplementalEvidence: []ServiceIdentityEvidence{
			{RootStationID: "111", Value: "Fox Soccer Plus (FSCPLHD)"}}},
		{ID: "east", StationID: "222", Name: "SHO2HD", CallSign: "SHO2HD", Included: true, SupplementalEvidence: []ServiceIdentityEvidence{
			{RootStationID: "222", Value: "Showtime 2 - East"}}},
		{ID: "west", StationID: "333", Name: "SHO2PHD", CallSign: "SHO2PHD", Included: true, SupplementalEvidence: []ServiceIdentityEvidence{
			{RootStationID: "333", Value: "Showtime 2", PresentationName: "Showtime 2 West"}}},
		{ID: "unknown", Name: "LOCALDT2", CallSign: "LOCALDT2", Affiliate: "INDEPENDENT", Included: true},
	}}
	rawBefore := ExportFromDraft(d)
	if err := attachCustomNameSignatures(d); err != nil {
		t.Fatal(err)
	}
	out := ExportCustomizedDraft(d)
	wants := map[string]string{"military": "Military History", "fox": "Fox Soccer Plus", "east": "Showtime 2", "west": "Showtime 2 West", "unknown": "LOCALDT2"}
	for _, c := range d.Channels {
		if c.DefaultExportName != wants[c.ID] || c.EffectiveExportName != wants[c.ID] || c.Name != c.CallSign || c.CustomName != "" {
			t.Fatalf("untouched row has incorrect or mutating projection: %+v", c)
		}
	}
	for _, rows := range out.Categories {
		for _, c := range rows {
			if c.Name != wants[c.ChannelID] {
				t.Fatalf("export differs from editor: %+v", c)
			}
			if c.ChannelID == "military" && (!slices.Contains(c.Aliases, "MILH") || !reflect.DeepEqual(c.EPGIDs, []string{"48999"}) || len(c.ExcludedAliases) != 1) {
				t.Fatalf("raw identity or stream rules were lost: %+v", c)
			}
		}
	}
	if !reflect.DeepEqual(rawBefore, ExportFromDraft(d)) {
		t.Fatal("default name leaked to matcher export")
	}
	d.Channels[0].CustomName = "My History"
	if err := attachCustomNameSignatures(d); err != nil {
		t.Fatal(err)
	}
	if d.Channels[0].DefaultExportName != "Military History" || d.Channels[0].EffectiveExportName != "My History" {
		t.Fatalf("override did not win: %+v", d.Channels[0])
	}
}

func TestDefaultExportNamesDoNotMergeOrSplitConsumerTargets(t *testing.T) {
	label := func(id, station, name, label string) DraftChannel {
		return DraftChannel{
			ID: id, StationID: station, Name: name, CallSign: name, Included: true, SupplementalEvidence: []ServiceIdentityEvidence{{RootStationID: station, Value: label}},
		}
	}
	d := &Draft{Channels: []DraftChannel{
		label("one", "11", "RAW1", "Same Label"), label("two", "22", "RAW2", "Same Label"),
		label("three", "33", "RAW3", "Raw1"), label("four", "44", "RAW4", "Other Label"),
		label("five", "55", "RAW4", "Different Label"),
		label("six", "66", "RAW6", "Safe Label"),
	}}
	if err := attachCustomNameSignatures(d); err != nil {
		t.Fatal(err)
	}
	for _, c := range d.Channels[:5] {
		if c.EffectiveExportName != c.Name {
			t.Fatalf("default merged or split consumer target: %+v", c)
		}
	}
	if d.Channels[5].EffectiveExportName != "Safe Label" {
		t.Fatalf("unique default held: %+v", d.Channels[5])
	}
	if err := ValidateCustomChannelName(d, "one", "Safe Label"); err == nil {
		t.Fatal("override silently displaced another target's visible default")
	}
}

func TestDefaultExportEastQualifierMatrix(t *testing.T) {
	for _, tc := range []struct {
		raw, want, override string
		regions             []string
	}{
		{raw: "Discovery - East", want: "Discovery"},
		{raw: "truTV (East)", want: "truTV"},
		{raw: "Food Network – East", want: "Food Network"},
		{raw: "BBC America — East", want: "BBC America"},
		{raw: "News East", want: "News East"},
		{raw: "East Coast News", want: "East Coast News"},
		{raw: "Showtime 2 West", want: "Showtime 2 West"},
		{raw: "Discovery - East", want: "Discovery (East)", override: "Discovery (East)"},
		{raw: "Discovery - East", want: "Discovery", regions: []string{"east"}},
		{raw: "Discovery - East", want: "Discovery - East", regions: []string{"west"}},
		{raw: "Discovery - East", want: "Discovery - East", regions: []string{"east", "west"}},
	} {
		c := DraftChannel{ID: "row", StationID: "56905", Name: "DSCHD", CallSign: "DSCHD", Included: true, CustomName: tc.override,
			AliasEvidence: []AliasEvidence{{Value: tc.raw, Sources: []string{"prismcast-network-catalog"}, Methods: []string{"exact station id"}}}}
		for _, feed := range tc.regions {
			c.ServiceEvidence = append(c.ServiceEvidence, ServiceIdentityEvidence{RootStationID: c.StationID, Value: tc.raw, ServiceFamily: tc.raw,
				SourceID: "prismcast-network-catalog", SourceRowID: "fixture", SourceRevision: "fixture", Feed: feed})
		}
		d := &Draft{Channels: []DraftChannel{c}}
		if err := attachCustomNameSignatures(d); err != nil {
			t.Fatal(err)
		}
		if d.Channels[0].EffectiveExportName != tc.want {
			t.Fatalf("%q, feeds %v: got %q want %q", tc.raw, tc.regions, d.Channels[0].EffectiveExportName, tc.want)
		}
	}
}
