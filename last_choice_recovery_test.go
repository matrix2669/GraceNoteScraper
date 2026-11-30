package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	"github.com/daniel-widrick/GraceNoteScraper/guide"
	liner "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

func lastChoiceRecoveryFixture(t *testing.T) (*dispatcharrServer, *fakeDispatcharrAPI, map[string]string) {
	t.Helper()
	s, api := newDispatcharrTestServer(t, true)
	config, _, _ := s.lineup.store.Get()
	s.lineup.state.UpdateForSource(&guide.TVGuide{LineupChannels: []guide.Channel{
		{ID: "100", PlacementID: "1001", ChannelNo: "2", CallSign: "TWO", Affiliate: "Two Network"},
	}}, config.Fingerprint())
	api.streams = []dispatcharr.Stream{{ID: 1, M3UAccountID: 3, Name: "US| Two Network HD", GroupName: "US| Entertainment"}}
	s.matcher = func(context.Context, string, string, []dispatcharr.MatchChannel, []dispatcharr.Stream, map[string]dispatcharr.Decision) (dispatcharr.CandidateSet, string, error) {
		return dispatcharr.CandidateSet{}, "test", nil
	}
	s.lineup.automaticProjection = s.projectAutomaticExclusions
	s.lineup.derivedRevision = s.derivedRevision
	w := httptest.NewRecorder()
	built, ok := s.buildReview(w, httptest.NewRequest(http.MethodGet, "/review", nil), true)
	if !ok {
		t.Fatalf("capture: %d %s", w.Code, w.Body.String())
	}
	view := built.response
	if view.CandidateCount != 1 || len(view.Supplemental.Candidates) != 1 {
		t.Fatalf("fixture requires one final card, got %d", view.CandidateCount)
	}
	return s, api, supplementalSaveBody(view, view.Supplemental.Candidates[0])
}

func lastChoiceReview(t *testing.T, s *dispatcharrServer) dispatcharrReviewResponse {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleReview(w, httptest.NewRequest(http.MethodGet, "/api/lineuparr/dispatcharr/review?limit=1", nil))
	var view dispatcharrReviewResponse
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &view) != nil {
		t.Fatalf("cached review: %d %s", w.Code, w.Body.String())
	}
	return view
}

func waitLastChoiceState(t *testing.T, s *dispatcharrServer, want string) supplementalImpactResponse {
	t.Helper()
	until := time.Now().Add(7 * time.Second)
	var status supplementalImpactResponse
	for time.Now().Before(until) {
		w := httptest.NewRecorder()
		s.handleSupplementalImpact(w, httptest.NewRequest(http.MethodGet, "/api/lineuparr/dispatcharr/supplemental-impact", nil))
		status = supplementalImpactResponse{}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &status) != nil {
			t.Fatalf("impact status: %d %s", w.Code, w.Body.String())
		}
		if status.State == want {
			return status
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected status %q, got %q: %s", want, status.State, status.Message)
	return status
}

// The controlled consumer reports the literal exported aliases it observed.
// The app still has to build the real prospective export and verify the result.
func lastChoiceMatchedAliases(request dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
	var export liner.ExportFile
	if err := json.Unmarshal([]byte(request.Proposed), &export); err != nil {
		return dispatcharr.ImpactResult{}, err
	}
	result := dispatcharr.ImpactResult{}
	for category, entries := range export.Categories {
		for index, entry := range entries {
			match := dispatcharr.ImpactMatch{Category: category, EntryIndex: index}
			for _, alias := range entry.Aliases {
				for _, stream := range request.Streams {
					if stream.Name == alias {
						match.Names = append(match.Names, alias)
						break
					}
				}
			}
			result.Proposed = append(result.Proposed, match)
		}
	}
	return result, nil
}

func TestLastChoiceWorkflowOnlyRecovery(t *testing.T) {
	for _, boundary := range []string{"queue", "install", "result", "inventory", "undo", "repeat", "deny"} {
		t.Run(boundary, func(t *testing.T) {
			s, api, choice := lastChoiceRecoveryFixture(t)
			if boundary == "deny" {
				choice["decision"] = "denied"
			}
			fetches := api.streamCalls
			var starts, writes, projections, primary atomic.Int32
			matcher := s.matcher
			s.matcher = func(ctx context.Context, source, digest string, channels []dispatcharr.MatchChannel, streams []dispatcharr.Stream, decisions map[string]dispatcharr.Decision) (dispatcharr.CandidateSet, string, error) {
				primary.Add(1)
				return matcher(ctx, source, digest, channels, streams, decisions)
			}
			var undoStatus atomic.Int32
			mutate := func() {
				writes.Add(1)
				if code := completeTMDBDuringReview(s); code != http.StatusOK {
					t.Errorf("workflow POST: %d", code)
				}
				if boundary == "inventory" {
					conn, _ := s.config.Get()
					s.cache.observe(conn.Fingerprint(), []dispatcharr.Stream{{ID: 999, Name: "Changed stream"}})
				}
				if boundary == "undo" {
					w := supplementalRequest(t, s, http.MethodDelete, "/api/lineuparr/dispatcharr/decision", map[string]string{"key": choice["key"]})
					undoStatus.Store(int32(w.Code))
				}
			}
			var once sync.Once
			s.cache.queueProjection = func() {
				projections.Add(1)
				if boundary == "queue" {
					once.Do(mutate)
				}
			}
			s.cache.beforeImpactInstall = func() {
				switch boundary {
				case "install", "inventory", "undo", "deny":
					once.Do(mutate)
				case "repeat":
					mutate()
				}
			}
			s.impactRunner = func(_ context.Context, request dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
				starts.Add(1)
				if boundary == "result" {
					once.Do(mutate)
				}
				return lastChoiceMatchedAliases(request)
			}
			s.startImpactCoordinator(context.Background())
			defer s.stopImpactCoordinator()
			w := supplementalRequest(t, s, http.MethodPost, "/api/lineuparr/dispatcharr/decision", choice)
			if w.Code != http.StatusOK {
				t.Fatalf("last choice: %d %s", w.Code, w.Body.String())
			}
			want, wantStarts, wantWrites := "complete", int32(1), int32(1)
			switch boundary {
			case "result":
				wantStarts = 2
			case "inventory":
				want, wantStarts = "refresh-required", 0
			case "undo":
				want, wantStarts = "check-needed", 0
			case "repeat":
				want, wantStarts, wantWrites = "stale", 0, 2
			}
			if boundary == "repeat" {
				until := time.Now().Add(5 * time.Second)
				for writes.Load() < wantWrites && time.Now().Before(until) {
					time.Sleep(10 * time.Millisecond)
				}
			}
			status := waitLastChoiceState(t, s, want)
			view := lastChoiceReview(t, s)
			t.Logf("state=%s cards=%d starts=%d workflow=%d union=%d primary=%d extra inventory fetches=%d", status.State, view.CandidateCount, starts.Load(), writes.Load(), projections.Load(), primary.Load(), api.streamCalls-fetches)
			if (boundary == "undo" && (undoStatus.Load() != http.StatusOK || view.CandidateCount == 0)) ||
				(want == "complete" && (view.CandidateCount != 0 || status.Unresolved || status.FindingsStale)) ||
				starts.Load() != wantStarts || writes.Load() != wantWrites || primary.Load() != 0 || api.streamCalls != fetches {
				t.Fatalf("unexpected retry, worker, or inventory behavior: unresolved=%t stale=%t rows=%+v", status.Unresolved, status.FindingsStale, status.Rows)
			}
		})
	}
}

func TestLastChoiceReplayChecksPromisedGenerationBeforeProjection(t *testing.T) {
	s, _, choice := lastChoiceRecoveryFixture(t)
	if w := supplementalRequest(t, s, http.MethodPost, "/api/lineuparr/dispatcharr/decision", choice); w.Code != http.StatusOK {
		t.Fatalf("last choice: %d %s", w.Code, w.Body.String())
	}
	baseline := s.captureImpactRetryInput()
	const revision = 1
	s.impactDirty = revision
	s.cache.impactDecisionRevision = revision
	s.impactLifecycle = "stale"
	if code := completeTMDBDuringReview(s); code != http.StatusOK {
		t.Fatalf("workflow POST: %d", code)
	}
	expected := s.retryWorkflowOnlyImpact(t.Context(), revision, baseline)
	if expected == nil {
		t.Fatal("expected workflow-only replay to be eligible")
	}
	if code := completeTMDBDuringReview(s); code != http.StatusOK {
		t.Fatalf("superseding workflow POST: %d", code)
	}
	var projections int
	s.cache.queueProjection = func() { projections++ }
	if s.finalCheckQueueClearFrom(t.Context(), revision, expected) || projections != 0 ||
		s.impactResponse().State != "stale" || s.retryWorkflowOnlyImpact(t.Context(), revision, baseline) != nil {
		t.Fatalf("superseded replay projected, retained permission, or reported the wrong status: projections=%d status=%s", projections, s.impactResponse().State)
	}
}
