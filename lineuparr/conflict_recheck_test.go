package lineuparr

import (
	"errors"
	"testing"
)

func TestConflictReplacementArchivesOnlyExactScopeAndIsAtomic(t *testing.T) {
	s := newTestService(t, "", "")
	write := func(f func() error) error { return f() }
	old := supplementalFixture()
	unrelated := old
	unrelated.StreamName = "Another Raw Stream"
	unrelated.StreamID++
	unrelated.StreamFingerprint = "other"
	unrelated.Key = SupplementalKey(unrelated)
	if err := s.SaveSupplementalDecisions("source", s.ReviewInputToken(), []SupplementalDecision{old, unrelated}, false, write); err != nil {
		t.Fatal(err)
	}
	// History from a different connection stays archived by retention of its
	// original record; it cannot veto the current connection's replacement.
	s.store.state.MatchDecisions["foreign"] = MatchDecision{Key: "foreign", ChannelID: old.ChannelID, DispatcharrFingerprint: "previous", StreamName: old.StreamName, Decision: "confirmed"}
	proposed := old
	proposed.OperationID = "conflict-op"
	proposed.Decision = "denied"
	input, state, name := s.ReviewInputToken(), s.ReviewStateToken(), s.ExportNameToken()
	call := func(proof, exportName string, guard func(func() error) error) ([]string, error) {
		return s.ReplaceConflictingStreamChoices("source", input, proof, exportName, []SupplementalDecision{proposed}, guard)
	}
	if _, err := call("old", name, write); !errors.Is(err, ErrStaleReview) {
		t.Fatalf("old proof changed state: %v", err)
	}
	if _, err := call(state, "old-export-name", write); !errors.Is(err, ErrStaleReview) {
		t.Fatalf("old export proof changed state: %v", err)
	}
	if _, err := call(state, name, func(func() error) error { return errors.New("injected disk failure") }); err == nil {
		t.Fatal("failed save reported success")
	}
	if s.ReviewStateToken() != state || len(s.store.state.ReplacedReviewChoices) != 0 {
		t.Fatal("failure leaked archive or replacement")
	}
	removed, err := call(state, name, write)
	if err != nil || len(removed) != 1 || removed[0] != old.Key {
		t.Fatalf("exact replacement: %v %v", removed, err)
	}
	reloaded, err := LoadStateStore(s.store.path)
	if err != nil {
		t.Fatal(err)
	}
	durable := NewService(reloaded, ServiceOptions{})
	active := durable.SupplementalDecisions("source")
	a := reloaded.state.ReplacedReviewChoices
	if durable.MatchDecisions("source")["foreign"].Decision != "confirmed" {
		t.Fatal("another connection was changed")
	}
	if err := durable.SaveSupplementalDecisions("source", durable.ReviewInputToken(), []SupplementalDecision{proposed}, true, write); err != nil {
		t.Fatalf("another connection blocked acknowledgement retry: %v", err)
	}
	if len(active) != 2 || active[old.Key].Decision != "denied" || active[unrelated.Key].Decision != "confirmed" ||
		len(a) != 1 || len(a[0].Supplemental) != 1 || a[0].Supplemental[0].Decision != "confirmed" || a[0].Operation != proposed.OperationID {
		t.Fatalf("invalid active or archived scope: %+v %+v", active, a)
	}
}
