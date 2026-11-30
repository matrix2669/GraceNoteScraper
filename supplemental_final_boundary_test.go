package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
)

func supplementalEmptyFinalFixture(t *testing.T) (*dispatcharrServer, *fakeDispatcharrAPI) {
	t.Helper()
	s, _ := supplementalServerFixture(t)
	api := s.client.(*fakeDispatcharrAPI)
	api.streams = []dispatcharr.Stream{{ID: 91, M3UAccountID: 3, Name: "Unrelated Feed", GroupName: "US | Misc"}}
	w := httptest.NewRecorder()
	view, ok := s.buildReview(w, httptest.NewRequest(http.MethodGet, "/review", nil), true)
	if !ok || view.response.ReviewStatus != "current" || view.response.CandidateCount != 0 || !view.response.Supplemental.Complete {
		t.Fatalf("expected a current empty capture: %d %s", w.Code, w.Body.String())
	}
	return s, api
}

func TestSupplementalCancelledPublicationSettlesAndFinalCheckStartsFreshJob(t *testing.T) {
	s, api := supplementalEmptyFinalFixture(t)
	fetches := api.streamCalls
	var starts atomic.Int32
	s.impactRunner = func(context.Context, dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
		starts.Add(1)
		return dispatcharr.ImpactResult{}, nil
	}

	// This hook runs after the outer queue gate and just before the inner
	// publication callback checks cancellation, with both ownership locks held.
	rejected := make(chan *supplementalImpactJob, 1)
	var once sync.Once
	s.cache.beforeImpactPublish = func(cancel context.CancelFunc) {
		once.Do(func() {
			cancel()
			rejected <- s.impact
		})
	}
	s.startImpactCoordinator(context.Background())
	defer s.stopImpactCoordinator()
	s.signalImpact()

	var abandoned *supplementalImpactJob
	select {
	case abandoned = <-rejected:
	case <-time.After(10 * time.Second):
		t.Fatal("completion callback was not reached")
	}
	select {
	case <-abandoned.done:
	case <-time.After(10 * time.Second):
		t.Fatal("cancelled worker did not exit")
	}

	s.impactMu.Lock()
	state, installed := abandoned.response.State, s.impactCompleted == abandoned
	s.impactMu.Unlock()
	if state != "cancelled" || installed || starts.Load() != 1 {
		t.Fatalf("cancelled job did not settle without proof: state=%s proof=%t starts=%d", state, installed, starts.Load())
	}

	w := supplementalRequest(t, s, http.MethodPost, "/supplemental-impact", map[string]any{})
	if w.Code != http.StatusAccepted {
		t.Fatalf("Final check: %d %s", w.Code, w.Body.String())
	}
	awaitSupplementalFinalState(t, s, "complete")
	s.impactMu.Lock()
	replacement := s.impactCompleted
	s.impactMu.Unlock()
	if replacement == nil || replacement == abandoned || starts.Load() != 2 || api.streamCalls != fetches {
		t.Fatalf("Final check reused the exited job or refreshed inventory: new proof=%t starts=%d fetches=%d", replacement != nil && replacement != abandoned, starts.Load(), api.streamCalls-fetches)
	}
	t.Logf("cancelled publication settled %s; Final check installed a different proof; starts=%d additional inventory fetches=%d", state, starts.Load(), api.streamCalls-fetches)
}

func TestSupplementalFinalInstallDistinguishesWorkflowDriftFromInventoryDrift(t *testing.T) {
	for _, kind := range []string{"workflow", "inventory", "undo"} {
		t.Run(kind, func(t *testing.T) {
			s, api := supplementalEmptyFinalFixture(t)
			fetches := api.streamCalls
			var starts atomic.Int32
			s.impactRunner = func(context.Context, dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
				starts.Add(1)
				return dispatcharr.ImpactResult{}, nil
			}
			mutated := make(chan int, 1)
			var once sync.Once
			s.cache.beforeImpactInstall = func() {
				once.Do(func() {
					switch kind {
					case "workflow":
						mutated <- completeTMDBDuringReview(s)
					case "inventory":
						conn, _ := s.config.Get()
						s.cache.observe(conn.Fingerprint(), []dispatcharr.Stream{{ID: 92, Name: "Different inventory"}})
						mutated <- http.StatusOK
					case "undo":
						s.deferImpactAfterUndo()
						mutated <- http.StatusOK
					}
				})
			}
			s.startImpactCoordinator(context.Background())
			defer s.stopImpactCoordinator()
			s.signalImpact()
			select {
			case status := <-mutated:
				if status != http.StatusOK {
					t.Fatalf("fixture mutation: HTTP %d", status)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("installation boundary was not reached")
			}

			want := map[string]string{"workflow": "stale", "inventory": "refresh-required", "undo": "check-needed"}[kind]
			awaitSupplementalFinalState(t, s, want)
			if starts.Load() != 0 {
				t.Fatalf("invalidated installation started a worker: %d", starts.Load())
			}
			if kind != "workflow" {
				return
			}

			w := httptest.NewRecorder()
			view, ok := s.buildReview(w, httptest.NewRequest(http.MethodGet, "/review", nil), false)
			if !ok || view.response.ReviewStatus != "current" || view.response.CandidateCount != 0 {
				t.Fatal("workflow bookkeeping invalidated the retained empty review")
			}
			check := supplementalRequest(t, s, http.MethodPost, "/supplemental-impact", map[string]any{})
			if check.Code != http.StatusAccepted {
				t.Fatalf("Final check: %d %s", check.Code, check.Body.String())
			}
			if result := awaitSupplementalFinalState(t, s, "complete"); result.Unresolved || result.FindingsStale || starts.Load() != 1 || api.streamCalls != fetches {
				t.Fatalf("Final check did not prove the retained review: result=%+v starts=%d extra fetches=%d", result, starts.Load(), api.streamCalls-fetches)
			}
			t.Logf("workflow conflict settled stale; Final check completed on retained capture; starts=%d extra fetches=%d", starts.Load(), api.streamCalls-fetches)
		})
	}
}

func awaitSupplementalFinalState(t *testing.T, s *dispatcharrServer, state string) supplementalImpactResponse {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		result := s.impactResponse()
		if result.State == state {
			return result
		}
		switch result.State {
		case "cancelled", "check-needed", "complete", "failed", "refresh-required", "stale", "waiting-cards":
			t.Fatalf("expected %s, got terminal state %+v", state, result)
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %s, last state %+v", state, result)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
