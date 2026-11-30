package main

import (
	"context"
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
	awaitImpact(t, s, "idle")
	if calls.Load() != 0 {
		t.Fatal("empty supplemental choices unnecessarily launched the matcher")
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
	awaitImpact(t, s, "complete")
	if calls.Load() != 2 {
		t.Fatal("explicit final check should run exactly once")
	}
}
