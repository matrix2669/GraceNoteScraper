package main

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

func TestScoredReviewHonorsCurrentSupplementalChoices(t *testing.T) {
	target := builder.DraftChannel{ID: "60179337", StationID: "60179", PlacementID: "60179337", CallSign: "FNCHD", Included: true}
	choice := builder.SupplementalDecision{Origin: builder.SupplementalOrigin, SourceFingerprint: "lineup", DispatcharrFingerprint: "connection",
		ChannelID: target.ID, StationID: target.StationID, PlacementID: target.PlacementID, RawCallSign: target.CallSign, Decision: "confirmed",
		StreamName: "US: FOX NEWS. UHD", StreamID: 7}
	candidate := dispatcharr.Candidate{ChannelID: target.ID, StreamName: "us:  fox news. uhd", StreamID: 99, Score: 100}
	for _, tc := range []struct {
		name   string
		change func(*builder.DraftChannel, *builder.SupplementalDecision, *dispatcharr.Candidate)
		keep   bool
	}{
		{"same literal, replacement physical ID", func(*builder.DraftChannel, *builder.SupplementalDecision, *dispatcharr.Candidate) {}, false},
		{"same denied", func(_ *builder.DraftChannel, d *builder.SupplementalDecision, _ *dispatcharr.Candidate) {
			d.Decision = "denied"
		}, false},
		{"different raw punctuation", func(_ *builder.DraftChannel, _ *builder.SupplementalDecision, c *dispatcharr.Candidate) {
			c.StreamName = "US: FOX NEWS UHD"
		}, true},
		{"different target", func(_ *builder.DraftChannel, _ *builder.SupplementalDecision, c *dispatcharr.Candidate) {
			c.ChannelID = "other"
		}, true},
		{"different source", func(_ *builder.DraftChannel, d *builder.SupplementalDecision, _ *dispatcharr.Candidate) {
			d.SourceFingerprint = "other"
		}, true},
		{"different connection", func(_ *builder.DraftChannel, d *builder.SupplementalDecision, _ *dispatcharr.Candidate) {
			d.DispatcharrFingerprint = "other"
		}, true},
		{"different raw placement", func(a *builder.DraftChannel, _ *builder.SupplementalDecision, _ *dispatcharr.Candidate) {
			a.PlacementID = "other"
		}, true},
		{"different station", func(a *builder.DraftChannel, _ *builder.SupplementalDecision, _ *dispatcharr.Candidate) {
			a.StationID = "other"
		}, true},
		{"different call sign", func(a *builder.DraftChannel, _ *builder.SupplementalDecision, _ *dispatcharr.Candidate) {
			a.CallSign = "OTHER"
		}, true},
		{"explicitly suppressed positive", func(a *builder.DraftChannel, d *builder.SupplementalDecision, _ *dispatcharr.Candidate) {
			a.SuppressedAliasEvidence = []builder.AliasEvidence{{Value: d.StreamName}}
		}, true},
		{"unresolved feed warning", func(_ *builder.DraftChannel, _ *builder.SupplementalDecision, c *dispatcharr.Candidate) {
			c.ReviewWarning = "Unresolved feed"
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, d, c := target, choice, candidate
			tc.change(&a, &d, &c)
			got := filterPreviouslyReviewedSupplemental([]dispatcharr.Candidate{c}, &builder.Draft{Channels: []builder.DraftChannel{a}}, "lineup", "connection", map[string]builder.SupplementalDecision{"saved": d})
			if (len(got) > 0) != tc.keep {
				t.Fatalf("keep=%t, got %+v", tc.keep, got)
			}
		})
	}
	deny := choice
	deny.Decision = "denied"
	if got := filterPreviouslyReviewedSupplemental([]dispatcharr.Candidate{candidate}, &builder.Draft{Channels: []builder.DraftChannel{target}}, "lineup", "connection", map[string]builder.SupplementalDecision{"yes": choice, "no": deny}); len(got) != 1 {
		t.Fatal("opposing saved choices cannot silently settle a scored proposal")
	}
}

func TestSupplementalSavedHistorySettlesLaterScoredOfferUntilUndo(t *testing.T) {
	s, initial := supplementalServerFixture(t)
	var group supplementalGroup
	for _, g := range initial.Supplemental.Candidates {
		if g.Alias == "US| Two Network HD" {
			group = g
			break
		}
	}
	if group.Key == "" {
		t.Fatal("fixture lacks a supplemental offer")
	}
	inputs, inventory := s.lineup.reviewInputsRevision(), s.inventoryObservationToken()
	s.reviewMu.Lock()
	for i, d := range group.Constituents {
		s.snapshot.candidates = append(s.snapshot.candidates, dispatcharr.Candidate{
			Key: fmt.Sprintf("scored-%d", i), Source: d.DispatcharrFingerprint, ChannelID: d.ChannelID,
			ChannelName: d.ChannelName, ChannelNumber: d.ChannelNumber, StreamID: d.StreamID,
			M3UAccountID: d.M3UAccountID, StreamName: d.StreamName, StreamHash: d.StreamFingerprint,
			NormalizedAlias: d.StreamName, Score: 100, NameScore: 100,
		})
	}
	scored := dispatcharr.GroupCandidates(s.snapshot.candidates)
	if len(scored) != 1 {
		s.reviewMu.Unlock()
		t.Fatalf("fixture scored groups: %d", len(scored))
	}
	oldToken := s.publishAdmissionLocked(inputs, snapshotIdentity(s.snapshot), inventory, s.operationScope, s.snapshot.candidates)[scored[0].Key]
	s.reviewMu.Unlock()
	if oldToken == "" {
		t.Fatal("fixture failed to issue overlapping primary offer")
	}
	w := supplementalRequest(t, s, "POST", "/decision", supplementalSaveBody(initial, group))
	if w.Code != 200 {
		t.Fatalf("save supplemental fixture: %d %s", w.Code, w.Body.String())
	}
	// No intervening GET: a second tab retaining the old scored offer cannot
	// save a primary choice that would override this supplemental history.
	w = supplementalRequest(t, s, "POST", "/decision", map[string]string{
		"key": scored[0].Key, "operation": oldToken, "decision": "denied",
	})
	cfg, _, _ := s.lineup.store.Get()
	if w.Code != 409 || len(s.lineup.builder.MatchDecisions(cfg.Fingerprint())) != 0 {
		t.Fatalf("obsolete primary offer changed saved state: %d %s", w.Code, w.Body.String())
	}
	review := func() dispatcharrReviewBuild {
		t.Helper()
		w := httptest.NewRecorder()
		got, ok := s.buildReview(w, httptest.NewRequest("GET", "/review", nil), false)
		if !ok || got.response.ReviewStatus != "current" {
			t.Fatalf("fixture review: %d %s %+v", w.Code, w.Body.String(), got.response)
		}
		return got
	}
	before := review()
	if len(before.candidates) != 0 || before.response.Supplemental.ConfirmedCount != 1 {
		t.Fatalf("duplicate scored offer or missing supplemental history: %+v", before.response)
	}
	w = supplementalRequest(t, s, "POST", "/decision", map[string]string{
		"key": scored[0].Key, "operation": oldToken, "decision": "denied",
	})
	if w.Code != 409 || len(s.lineup.builder.MatchDecisions(cfg.Fingerprint())) != 0 {
		t.Fatalf("ordinary review rearmed obsolete offer: %d %s", w.Code, w.Body.String())
	}
	w = supplementalRequest(t, s, "DELETE", "/decision", map[string]string{"key": group.Key})
	if w.Code != 200 {
		t.Fatalf("Undo: %d %s", w.Code, w.Body.String())
	}
	after := review()
	if len(after.candidates) != len(group.Constituents) || after.response.Supplemental.ConfirmedCount != 0 {
		t.Fatalf("Undo did not restore scored offers: %+v", after.response)
	}
}
