package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

func TestImpactConflictReopensAnAlreadySavedLiteral(t *testing.T) {
	s, initial := supplementalServerFixture(t)
	g := initial.Supplemental.Candidates[0]
	if w := supplementalRequest(t, s, "POST", "/decision", supplementalSaveBody(initial, g)); w.Code != 200 {
		t.Fatalf("fixture save: %d %s", w.Code, w.Body.String())
	}
	cfg, _, _ := s.lineup.store.Get()
	old := s.lineup.builder.SupplementalDecisions(cfg.Fingerprint())
	s.impact = &supplementalImpactJob{
		inputs: s.lineup.reviewInputsRevision(), snapshot: snapshotIdentity(s.snapshot), inventory: s.inventoryObservationToken(),
		state: s.lineup.builder.ReviewStateToken(), exportNameToken: s.lineup.builder.ExportNameToken(), connection: s.snapshot.dispatcharrFingerprint,
		reset: s.lineup.builder.ResetGeneration(),
		response: supplementalImpactResponse{State: "complete", ID: "validation", Fingerprint: "proof", Unresolved: true,
			Rows: []supplementalImpactRow{{ChannelID: g.ChannelID, Unavailable: []string{"Old unavailable name"}}}},
	}
	// No card can be made from coverage warnings alone.
	read := func() dispatcharrReviewResponse {
		t.Helper()
		w := httptest.NewRecorder()
		b, ok := s.buildReview(w, httptest.NewRequest("GET", "/review", nil), false)
		if !ok {
			t.Fatalf("read: %d %s", w.Code, w.Body.String())
		}
		return b.response
	}
	for _, x := range read().Supplemental.Candidates {
		if strings.HasPrefix(x.Key, "supp:conflict:") {
			t.Fatal("coverage warning became actionable")
		}
	}
	for _, d := range g.Constituents {
		s.impact.response.Rows[0].Recheck = append(s.impact.response.Rows[0].Recheck, supplementalImpactPhysical{d.StreamName, d.M3UAccountID, d.StreamID})
	}
	view := read()
	var conflict supplementalGroup
	for _, x := range view.Supplemental.Candidates {
		if strings.HasPrefix(x.Key, "supp:conflict:") {
			conflict = x
			break
		}
	}
	if conflict.Key == "" || !conflict.NeedsReview || !strings.Contains(conflict.ReviewWarning, "again") || conflict.StreamCount != g.StreamCount {
		t.Fatalf("eligible saved name not reoffered: %+v", view.Supplemental)
	}
	for k, d := range old {
		if current, ok := s.lineup.builder.SupplementalDecisions(cfg.Fingerprint())[k]; !ok || current.Decision != d.Decision {
			t.Fatal("reading conflicts changed an active choice")
		}
	}
	body := supplementalSaveBody(view, conflict)
	body["decision"] = "denied"
	for i := 0; i < 2; i++ {
		if w := supplementalRequest(t, s, "POST", "/decision", body); w.Code != 200 {
			t.Fatalf("replace/retry %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	saved := s.lineup.builder.SupplementalDecisions(cfg.Fingerprint())
	if len(saved) != len(old) || len(saved) == 0 {
		t.Fatalf("replacement changed number of scoped choices: %d vs %d", len(saved), len(old))
	}
	for _, d := range saved {
		if d.Decision != "denied" || d.OperationID != body["operation"] || d.Origin != builder.SupplementalOrigin {
			t.Fatalf("old or invalid choice remained active: %+v", d)
		}
	}
	// The old proof cannot create additional offers after that save.
	for _, x := range read().Supplemental.Candidates {
		if strings.HasPrefix(x.Key, "supp:conflict:") {
			t.Fatal("older proof reopened the replacement")
		}
	}
}
