package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
)

func TestFinalReviewCheckAfterMultipleUndos(t *testing.T) {
	s, view := supplementalServerFixture(t)
	groups := view.Supplemental.Candidates
	if len(groups) < 2 {
		t.Fatal("fixture requires two different review cards")
	}
	var calls atomic.Int32
	s.impactRunner = func(context.Context, dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
		calls.Add(1)
		return dispatcharr.ImpactResult{}, nil
	}
	// Persist two choices before the coalescer is started, then verify both
	// explicit decision DELETEs through the same outer observer wired in main.
	for _, g := range groups[:2] {
		if w := supplementalRequest(t, s, "POST", "/decision", supplementalSaveBody(view, g)); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	s.startImpactCoordinator(context.Background())
	defer s.stopImpactCoordinator()
	// An ordinary earlier signal is pending; Undo supersedes it.
	s.signalImpact()
	handler := s.observeReviewMutations(http.HandlerFunc(s.handleDecision))
	for _, g := range groups[:2] {
		r := httptest.NewRequest("DELETE", "/api/lineuparr/dispatcharr/decision", strings.NewReader(`{"key":"`+g.Key+`"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || s.impactResponse().State != "check-needed" {
			t.Fatalf("undo: %d %s, impact %s", w.Code, w.Body.String(), s.impactResponse().State)
		}
	}
	config, _, _ := s.lineup.store.Get()
	if len(s.lineup.builder.SupplementalDecisions(config.Fingerprint())) != 0 {
		t.Fatal("undo did not clear both scoped choices")
	}
	// An unrelated successful workflow save cannot turn Undo into a check.
	s.signalImpact()
	time.Sleep(850 * time.Millisecond)
	if calls.Load() != 0 || s.impactResponse().State != "check-needed" {
		t.Fatal("Undo or ordinary signal queued a new check")
	}
	if w := supplementalRequest(t, s, "POST", "/supplemental-impact", map[string]any{}); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	awaitImpact(t, s, "waiting-cards")
	if calls.Load() != 0 {
		t.Fatal("manual final check bypassed remaining cards")
	}
}

func TestFinalReviewCheckUndoCancelsWithoutReplacement(t *testing.T) {
	s, view := supplementalServerFixture(t)
	first, second := view.Supplemental.Candidates[0], view.Supplemental.Candidates[1]
	if w := supplementalRequest(t, s, "POST", "/decision", supplementalSaveBody(view, first)); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	started := make(chan struct{})
	stopped := make(chan struct{})
	var calls atomic.Int32
	s.impactRunner = func(ctx context.Context, _ dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			close(stopped)
			return dispatcharr.ImpactResult{}, ctx.Err()
		}
		return dispatcharr.ImpactResult{}, nil
	}
	s.startImpactCoordinator(context.Background())
	defer s.stopImpactCoordinator()
	if w := supplementalRequest(t, s, "POST", "/decision", supplementalSaveBody(view, second)); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("earlier save did not start")
	}
	if w := supplementalRequest(t, s, "DELETE", "/decision", map[string]string{"key": second.Key}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("obsolete work was not cancelled")
	}
	if calls.Load() != 1 || s.impactResponse().State != "check-needed" {
		t.Fatal("undo restarted work or hid the final-check state")
	}
	if w := supplementalRequest(t, s, "POST", "/supplemental-impact", map[string]any{}); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	awaitImpact(t, s, "waiting-cards")
	if calls.Load() != 1 {
		t.Fatal("manual final check bypassed the card restored by Undo")
	}
}

func TestFinalReviewWaitsForOffPageCards(t *testing.T) {
	s, _ := supplementalServerFixture(t)
	var calls atomic.Int32
	s.impactRunner = func(context.Context, dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
		calls.Add(1)
		return dispatcharr.ImpactResult{}, nil
	}
	s.startImpactCoordinator(context.Background())
	defer s.stopImpactCoordinator()
	get := func() dispatcharrReviewResponse {
		t.Helper()
		w := httptest.NewRecorder()
		s.handleReview(w, httptest.NewRequest("GET", "/review?limit=1", nil))
		var view dispatcharrReviewResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil {
			t.Fatalf("cached review failed: %d", w.Code)
		}
		return view
	}
	view := get()
	if view.CandidateCount < 2 || len(view.ReviewItems) != 1 {
		t.Fatalf("fixture needs off-page cards, got %d/%d", len(view.ReviewItems), view.CandidateCount)
	}
	for view.CandidateCount != 0 {
		key := view.ReviewItems[0].(map[string]any)["key"].(string)
		w := supplementalRequest(t, s, "POST", "/decision", map[string]string{"key": key, "operation": view.DecisionTokens[key], "decision": "confirmed"})
		if w.Code != 200 {
			t.Fatalf("decision failed: %d %s", w.Code, w.Body.String())
		}
		view = get()
		if view.CandidateCount != 0 {
			awaitImpact(t, s, "waiting-cards")
			if calls.Load() != 0 {
				t.Fatal("scan started while off-page cards remained")
			}
		}
	}
	awaitImpact(t, s, "complete")
	if calls.Load() != 1 {
		t.Fatalf("final check count = %d", calls.Load())
	}
}

func TestFinalReviewEmptyWithoutSupplementalChoicesRequiresProof(t *testing.T) {
	s, _ := supplementalServerFixture(t)
	api := s.client.(*fakeDispatcharrAPI)
	api.streams = []dispatcharr.Stream{{ID: 91, M3UAccountID: 3, Name: "Unrelated Feed", GroupName: "US | Misc"}}
	w := httptest.NewRecorder()
	built, ok := s.buildReview(w, httptest.NewRequest("GET", "/review", nil), true)
	if !ok || built.response.CandidateCount != 0 {
		t.Fatalf("empty queue fixture failed: %v count=%d", ok, built.response.CandidateCount)
	}
	var calls atomic.Int32
	s.impactRunner = func(context.Context, dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
		calls.Add(1)
		return dispatcharr.ImpactResult{}, nil
	}
	s.startImpactCoordinator(context.Background())
	defer s.stopImpactCoordinator()
	s.deferImpactAfterUndo()
	if calls.Load() != 0 || s.impactResponse().State != "check-needed" {
		t.Fatal("Undo boundary must stay incomplete without starting validation")
	}
	if w := supplementalRequest(t, s, "POST", "/supplemental-impact", map[string]any{}); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	awaitImpact(t, s, "complete")
	if calls.Load() != 1 {
		t.Fatalf("empty queue signed off without one final comparison: %d", calls.Load())
	}
}
