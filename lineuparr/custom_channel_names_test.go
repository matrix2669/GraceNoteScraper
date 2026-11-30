package lineuparr

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestLineupCustomNameDurableAndSaveFailureKeepsPreviousChoice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := LoadStateStore(path)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, ServiceOptions{})
	name := "  Example West  "
	if err := svc.UpdateChannel("lineup", "one", ChannelUpdate{CustomName: &name, CustomNameIdentity: &ChannelNameIdentity{StationID: "1", Number: "2", CallSign: "FOO"}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadStateStore(path)
	if err != nil || loaded.state.CustomNames["one"].Name != "Example West" || loaded.state.CustomNameSourceFingerprint != "lineup" {
		t.Fatalf("durable name did not round trip with source: %v", err)
	}
	st.beforeSave = func(string) error { return errors.New("fixture failure") }
	clear := ""
	if err := svc.UpdateChannel("lineup", "one", ChannelUpdate{CustomName: &clear}); err == nil {
		t.Fatal("write failure not reported")
	}
	if got := st.state.CustomNames["one"].Name; got != "Example West" {
		t.Fatalf("failed reset leaked into live state: %q", got)
	}
}

func TestLineupCustomNameDisablesConflictingProposalWhenLineupChanges(t *testing.T) {
	d := &Draft{Channels: []DraftChannel{
		{ID: "a", Name: "OLD", CustomName: "Example West", Included: true, Category: "Sports", Number: "2", Aliases: []string{"OLDHD"}, ExcludedAliases: []string{"Denied*"}},
		{ID: "b", Name: "Example  WEST", Included: true, Category: "News", Number: "3"},
	}}
	if err := attachCustomNameSignatures(d); err != nil {
		t.Fatal(err)
	}
	if !d.Channels[0].CustomNameConflict || ExportCustomizedDraft(d).Categories["Sports"][0].Name != "OLD" {
		t.Fatal("a newly colliding name must not pool independent streams across categories")
	}
	d.Channels[1].Included = false
	if err := attachCustomNameSignatures(d); err != nil {
		t.Fatal(err)
	}
	out := ExportCustomizedDraft(d).Categories["Sports"][0]
	if d.Channels[0].CustomNameConflict || out.Name != "Example West" || !slices.Contains(out.Aliases, "OLD") ||
		!slices.Contains(out.Aliases, "OLDHD") || !slices.Contains(out.ExcludedAliases, `Denied\*`) {
		t.Fatalf("override did not preserve old identity and rules: %+v", out)
	}
	if d.Channels[0].Name != "OLD" || len(d.Channels[0].Aliases) != 1 {
		t.Fatal("export mutated underlying draft")
	}
}

func TestLineupCustomNameCannotSplitSharedConsumerPlacement(t *testing.T) {
	d := &Draft{Channels: []DraftChannel{
		{ID: "a", StationID: "station", PlacementID: "same", Name: "OLD", CustomName: "Attempted Change", Included: true, Category: "Sports", Number: "2.1", Aliases: []string{"OLDHD"}},
		{ID: "b", StationID: "station", PlacementID: "same", Name: "OLD", Included: true, Category: "Sports", Number: "1002", ExcludedAliases: []string{"Denied*"}},
	}}
	if err := ValidateCustomChannelName(d, "a", "Attempted Change"); err == nil {
		t.Fatal("shared edit accepted")
	}
	if err := ValidateCustomChannelName(d, "a", ""); err != nil {
		t.Fatalf("shared reset rejected: %v", err)
	}
	if err := attachCustomNameSignatures(d); err != nil {
		t.Fatal(err)
	}
	raw, custom := ExportFromDraft(d), ExportCustomizedDraft(d)
	if !reflect.DeepEqual(raw, custom) || !d.Channels[0].CustomNameConflict || !d.Channels[0].CustomNameShared || !d.Channels[1].CustomNameShared {
		t.Fatal("held custom label changed grouping or stream rules")
	}
	rows := custom.Categories["Sports"]
	if len(rows) != 2 || rows[0].Name != "OLD" || rows[1].Name != "OLD" || fmt.Sprint(rows[1].Number) != "2.1" ||
		!slices.Contains(rows[0].Aliases, "OLDHD") || !slices.Contains(rows[1].ExcludedAliases, `Denied\*`) {
		t.Fatalf("shared export rules changed: %+v", rows)
	}
}

func TestLineupCustomNameCannotSplitSameNameAndGroupAcrossStations(t *testing.T) {
	d := &Draft{Channels: []DraftChannel{
		{ID: "a", StationID: "one", Name: "OLD", CustomName: "Other", Included: true, Category: "Sports"},
		{ID: "b", StationID: "two", Name: "OLD", Included: true, Category: "Sports"},
	}}
	if err := ValidateCustomChannelName(d, "a", "Other"); err == nil {
		t.Fatal("consumer-coalesced cross-station channel allowed to split")
	}
	if !reflect.DeepEqual(ExportFromDraft(d), ExportCustomizedDraft(d)) {
		t.Fatal("cross-station duplicate split")
	}
}

func TestCustomNameResetBackupMixedSources(t *testing.T) {
	store, err := LoadStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, ServiceOptions{})
	included := false
	if err := svc.UpdateChannel("A", "a", ChannelUpdate{Included: &included}); err != nil {
		t.Fatal(err)
	}
	name := "Manual B"
	if err := svc.UpdateChannel("B", "b", ChannelUpdate{CustomName: &name, CustomNameIdentity: &ChannelNameIdentity{StationID: "b", Number: "2", CallSign: "B"}}); err != nil {
		t.Fatal(err)
	}
	if store.state.SourceFingerprint != "A" || !svc.ResetRecoveryMatchesSource("B") {
		t.Fatal("fixture must retain mixed ownership")
	}
	backup, err := svc.ResetBuilder("B", svc.BuilderResetToken(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := svc.LatestResetRecovery("B"); got == nil || got.ID != backup {
		t.Fatalf("B backup undiscoverable: %+v", got)
	}
	if err := svc.UpdateChannel("B", "b-choice", ChannelUpdate{Included: &included}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResetBuilder("B", svc.BuilderResetToken(), backup, false); err != nil {
		t.Fatal(err)
	}
	if store.state.CustomNames["b"].Name != name || store.state.Channels["a"].Included != nil || store.state.Channels["b-choice"].Included == nil {
		t.Fatal("mixed-source restore did not restore only B names")
	}
}

func TestReviewResetAndRestorePreserveOtherSourceCustomNames(t *testing.T) {
	store, err := LoadStateStore(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, ServiceOptions{})
	included := false
	if err := svc.UpdateChannel("A", "a", ChannelUpdate{Included: &included}); err != nil {
		t.Fatal(err)
	}
	id := &ChannelNameIdentity{StationID: "1", Number: "2", CallSign: "TV"}
	old, newName := "Old B", "New B"
	if err := svc.UpdateChannel("B", "b", ChannelUpdate{CustomName: &old, CustomNameIdentity: id}); err != nil {
		t.Fatal(err)
	}
	back, err := svc.ResetBuilder("A", svc.BuilderResetToken(), "", false)
	if err != nil || store.state.CustomNames["b"].Name != old || len(store.state.Channels) != 0 {
		t.Fatal("A reset removed B names or did not clear A choices", err)
	}
	if err := svc.UpdateChannel("B", "b", ChannelUpdate{CustomName: &newName, CustomNameIdentity: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResetBuilder("A", svc.BuilderResetToken(), back, false); err != nil {
		t.Fatal(err)
	}
	if store.state.CustomNames["b"].Name != newName || store.state.CustomNameSourceFingerprint != "B" || store.state.Channels["a"].Included == nil {
		t.Fatal("A restore overwrote B names or failed to recover A choices")
	}
}
