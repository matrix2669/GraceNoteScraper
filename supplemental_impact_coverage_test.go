package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

func TestSupplementalImpactClassifiesCoverageAndRecheck(t *testing.T) {
	channel := builder.DraftChannel{ID: "channel", StationID: "station", PlacementID: "placement", CallSign: "RAW", Number: "1", Name: "Target", Included: true}
	draft := &builder.Draft{Channels: []builder.DraftChannel{channel, {ID: "no-feed", Number: "2", Name: "No Feed", Included: true}}}
	choice := func(label, fingerprint, decision string) builder.SupplementalDecision {
		return builder.SupplementalDecision{ChannelID: channel.ID, StationID: channel.StationID, PlacementID: channel.PlacementID, RawCallSign: channel.CallSign, DispatcharrFingerprint: "connection", Decision: decision, StreamName: label, StreamFingerprint: fingerprint}
	}
	inventory := []dispatcharr.IdentityStream{
		{Name: "approved  REMOVAL", ID: 1, AccountID: 1, Fingerprint: "remove"},
		{Name: "Unintended Loss", ID: 2, AccountID: 1, Fingerprint: "loss"},
		{Name: "Saved Still Unmatched", ID: 3, AccountID: 1, Fingerprint: "unmatched"},
		{Name: "Same Deny", ID: 4, AccountID: 1, Fingerprint: "denied"},
		{Name: "same  deny", ID: 5, AccountID: 1, Fingerprint: "variant"},
		{Name: "same  deny", ID: 5, AccountID: 1, Fingerprint: "variant"},
		{Name: "Foreign Decision", ID: 6, AccountID: 1, Fingerprint: "foreign"},
	}
	choices := map[string]builder.SupplementalDecision{
		"gone":      choice("No Longer Available", "gone", "confirmed"),
		"remove":    choice("Approved Removal", "remove", "denied"),
		"unmatched": choice("Saved Still Unmatched", "unmatched", "confirmed"),
		"denied":    choice("Same Deny", "denied", "denied"),
	}
	primary := map[string]builder.MatchDecision{
		"foreign": {ChannelID: channel.ID, DispatcharrFingerprint: "other-connection", StreamName: "Foreign Decision", Decision: "denied"},
	}
	result := dispatcharr.ImpactResult{
		Baseline: []dispatcharr.ImpactMatch{{Category: "Uncategorized", Names: []string{"approved  REMOVAL", "Unintended Loss", "Same Deny", "Foreign Decision"}}},
		Proposed: []dispatcharr.ImpactMatch{{Category: "Uncategorized", Names: []string{"same  deny"}}},
	}
	rows := compareSupplementalImpact(draft, inventory, choices, primary, result, "connection")
	if len(rows) != 2 || rows[0].ChannelID != "channel" || !rows[1].NoMatch || len(rows[1].ProtectedConflicts) != 0 {
		t.Fatalf("no-match-only coverage row missing or classified as conflict: %+v", rows)
	}
	row := rows[0]
	if !reflect.DeepEqual(row.Unavailable, []string{"No Longer Available"}) || len(row.Missed) != 1 || row.Missed[0].Name != "Saved Still Unmatched" || row.NoMatch {
		t.Fatalf("missing inventory mixed with present conflict: %+v", row)
	}
	rules := strings.Join(row.ProtectedConflicts, ";")
	if strings.Contains(strings.ToLower(rules), "approved  removal") || strings.Contains(rules, "No Longer Available") || !strings.Contains(rules, "Previously matched name lost: Foreign Decision") ||
		!strings.Contains(rules, "Previously matched name lost: Unintended Loss") || !strings.Contains(rules, "Saved supplemental denial still matches: Same Deny") {
		t.Fatalf("expected exact suppression and preserved conflicts: %s", rules)
	}
	want := []supplementalImpactPhysical{{"Foreign Decision", 1, 6}, {"Same Deny", 1, 4}, {"Saved Still Unmatched", 1, 3}, {"Unintended Loss", 1, 2}, {"same  deny", 1, 5}}
	if !reflect.DeepEqual(row.Recheck, want) {
		t.Fatalf("recheck %v, want %v", row.Recheck, want)
	}
}

func TestSupplementalImpactPreservesReplacementContinuity(t *testing.T) {
	c := builder.DraftChannel{ID: "target", StationID: "station", PlacementID: "position", CallSign: "RAW", Name: "Target", Included: true}
	draft := &builder.Draft{Channels: []builder.DraftChannel{c}}
	pick := builder.SupplementalDecision{ChannelID: c.ID, StationID: c.StationID, PlacementID: c.PlacementID, RawCallSign: c.CallSign,
		DispatcharrFingerprint: "conn", Decision: "confirmed", StreamName: "Example Sports", StreamID: 1, M3UAccountID: 1, StreamFingerprint: "retired"}
	choices := map[string]builder.SupplementalDecision{"pick": pick}
	inventory := []dispatcharr.IdentityStream{{Name: "example  SPORTS", ID: 2, AccountID: 2, Fingerprint: "replacement"}}
	proposed := dispatcharr.ImpactResult{Proposed: []dispatcharr.ImpactMatch{{Category: "Uncategorized", Names: []string{inventory[0].Name}}}}
	row := compareSupplementalImpact(draft, inventory, choices, nil, proposed, "conn")[0]
	if len(row.Matched) != 1 || len(row.Missed)+len(row.Extra)+len(row.Unavailable)+len(row.Recheck)+len(row.SameNameConflicts) != 0 {
		t.Fatalf("single matching same-literal replacement incorrectly reopened: %+v", row)
	}
	inventory = append(inventory, dispatcharr.IdentityStream{Name: "Example sports", ID: 3, AccountID: 3, Fingerprint: "second"})
	row = compareSupplementalImpact(draft, inventory, choices, nil, proposed, "conn")[0]
	if len(row.Missed) != 1 || len(row.Unavailable) != 0 || len(row.Recheck) != 2 || len(row.SameNameConflicts) == 0 || len(row.Extra) != 0 {
		t.Fatalf("present but unmatched name variant or unresolved replacement ambiguity hidden: %+v", row)
	}
}
