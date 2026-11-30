package main

import (
	"context"
	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestQueueEvidenceFullUnionAndDeferredCheapGuards(t *testing.T) {
	s, _ := supplementalServerFixture(t)
	var projected atomic.Int32
	s.cache.queueProjection = func() { projected.Add(1) }
	// Reading one card still computes and proves the full union.
	w := httptest.NewRecorder()
	s.handleReview(w, httptest.NewRequest("GET", "/review?limit=1", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if s.finalCheckQueueClear(context.Background(), 0) || s.impactResponse().State != "waiting-cards" {
		t.Fatal("prefix inferred empty")
	}
	if projected.Load() != 1 {
		t.Fatal("same-generation full union was rebuilt")
	}
	s.cache.queueMu.Lock()
	s.cache.queueEvidence = nil
	s.cache.queueMu.Unlock()
	s.deferImpactAfterUndo()
	if s.finalCheckQueueClear(context.Background(), 1) || projected.Load() != 1 {
		t.Fatal("Undo projected the queue")
	}
	if s.finalCheckQueueClear(context.Background(), 0) || projected.Load() != 1 {
		t.Fatal("superseded gate projected the queue")
	}
}

func TestQueueEvidenceFallbackCoalescesAndNeverCrossesSave(t *testing.T) {
	s, view := supplementalServerFixture(t)
	var projected atomic.Int32
	s.cache.queueProjection = func() { projected.Add(1) }
	for i := 0; i < 2; i++ {
		if s.finalCheckQueueClear(context.Background(), 0) {
			t.Fatal("cards remain")
		}
	}
	if projected.Load() != 1 {
		t.Fatalf("two gates made %d full projections", projected.Load())
	}
	if w := supplementalRequest(t, s, "POST", "/decision", supplementalSaveBody(view, view.Supplemental.Candidates[0])); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if s.finalCheckQueueClear(context.Background(), 0) {
		t.Fatal("off-page card lost after save")
	}
	if projected.Load() != 2 {
		t.Fatalf("stale evidence reused across save: %d", projected.Load())
	}
}

func TestReviewGETCannotRecoverValidation(t *testing.T) {
	s, _ := supplementalServerFixture(t)
	s.startImpactCoordinator(context.Background())
	defer s.stopImpactCoordinator()
	s.impactMu.Lock()
	s.impactLifecycle = "failed"
	before := s.impactDirty
	s.impactMu.Unlock()
	w := httptest.NewRecorder()
	s.handleReview(w, httptest.NewRequest("GET", "/review?recoverValidation=true&limit=1", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	if s.impactDirty != before || s.impactLifecycle != "failed" {
		t.Fatal("observational GET scheduled work")
	}
}

func TestReviewMutationProducerAudit(t *testing.T) {
	for _, path := range []string{"/api/lineuparr/workflow", "/api/lineuparr/publish", "/api/lineuparr/dispatcharr/decision", "/api/lineuparr/provider-address/search", "/api/setup/share-links", "/api/lineuparr/alias-index/run", "/api/lineuparr/dispatcharr/supplemental-impact"} {
		if reviewMutationInvalidates("POST", path) {
			t.Fatalf("non-input or independently signalled producer %s", path)
		}
	}
	for _, path := range []string{"/api/lineuparr/channel", "/api/lineuparr/alias", "/api/lineuparr/categories", "/api/lineuparr/reset", "/api/lineuparr/dispatcharr/config", "/api/lineuparr/dispatcharr/automatic-exclusions"} {
		if !reviewMutationInvalidates("POST", path) || reviewMutationInvalidates("GET", path) {
			t.Fatal(path)
		}
	}
}

func TestCompetingRefreshDoesNotInterruptValidation(t *testing.T) {
	s, _ := supplementalServerFixture(t)
	var cancelled atomic.Bool
	s.impact = &supplementalImpactJob{response: supplementalImpactResponse{State: "running"}, cancel: func() { cancelled.Store(true) }}
	s.refreshMu.Lock()
	w := httptest.NewRecorder()
	s.handleReview(w, httptest.NewRequest("GET", "/review?refresh=true", nil))
	s.refreshMu.Unlock()
	if w.Code != 409 || cancelled.Load() || s.impactRefreshes != 0 {
		t.Fatalf("rejected refresh changed validation: %d %v %d", w.Code, cancelled.Load(), s.impactRefreshes)
	}
}

func TestSupplementalGateCannotAdoptSupersedingGeneration(t *testing.T) {
	for _, mutation := range []string{"undo", "decision", "inventory"} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := supplementalServerFixture(t)
			// Current successful empty capture, with a full real gate.
			api := s.client.(*fakeDispatcharrAPI)
			api.streams = []dispatcharr.Stream{{ID: 91, M3UAccountID: 3, Name: "Unrelated Feed", GroupName: "US | Misc"}}
			if _, ok := s.buildReview(httptest.NewRecorder(), httptest.NewRequest("GET", "/review", nil), true); !ok {
				t.Fatal("capture")
			}
			if !s.finalCheckQueueClear(context.Background(), 0) {
				t.Fatal("expected empty")
			}
			ctx := s.withImpactGate(context.Background(), 0)
			var started atomic.Int32
			s.impactRunner = func(context.Context, dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
				started.Add(1)
				return dispatcharr.ImpactResult{}, nil
			}
			switch mutation {
			case "undo":
				s.deferImpactAfterUndo()
			case "decision":
				cfg, _, _ := s.lineup.store.Get()
				if err := s.lineup.builder.SetTMDBDisposition(cfg.Fingerprint(), "complete", time.Now()); err != nil {
					t.Fatal(err)
				}
			case "inventory":
				conn, _ := s.config.Get()
				s.cache.observe(conn.Fingerprint(), nil)
			}
			w := httptest.NewRecorder()
			s.startSupplementalImpact(w, httptest.NewRequest(http.MethodPost, "/background-validation", nil).WithContext(ctx), true)
			if w.Code != 409 || started.Load() != 0 {
				t.Fatalf("new generation inherited old empty proof: %d/%d", w.Code, started.Load())
			}
		})
	}
}

func TestSupplementalGateAtomicInstallationRejectsSupersedingMutation(t *testing.T) {
	for _, mutation := range []string{"undo", "decision", "inventory", "completed-impact"} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := supplementalServerFixture(t)
			api := s.client.(*fakeDispatcharrAPI)
			api.streams = []dispatcharr.Stream{{ID: 91, M3UAccountID: 3, Name: "Unrelated Feed", GroupName: "US | Misc"}}
			if _, ok := s.buildReview(httptest.NewRecorder(), httptest.NewRequest("GET", "/review", nil), true); !ok {
				t.Fatal("capture")
			}
			if !s.finalCheckQueueClear(context.Background(), 0) {
				t.Fatal("expected empty")
			}
			ctx := s.withImpactGate(context.Background(), 0)
			var started atomic.Int32
			s.impactRunner = func(context.Context, dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
				started.Add(1)
				return dispatcharr.ImpactResult{}, nil
			}
			s.cache.beforeImpactInstall = func() {
				switch mutation {
				case "undo":
					s.deferImpactAfterUndo()
				case "decision":
					cfg, _, _ := s.lineup.store.Get()
					if err := s.lineup.builder.SetTMDBDisposition(cfg.Fingerprint(), "complete", time.Now()); err != nil {
						t.Fatal(err)
					}
				case "completed-impact":
					s.impactMu.Lock()
					s.impactCompleted = &supplementalImpactJob{response: supplementalImpactResponse{State: "complete"}}
					s.impactMu.Unlock()
				case "inventory":
					conn, _ := s.config.Get()
					s.cache.observe(conn.Fingerprint(), nil)
				}
			}
			w := httptest.NewRecorder()
			s.startSupplementalImpact(w, httptest.NewRequest(http.MethodPost, "/background-validation", nil).WithContext(ctx), true)
			if w.Code != 409 || started.Load() != 0 || s.impact != nil {
				t.Fatalf("superseding installation launched worker: %d/%d", w.Code, started.Load())
			}
		})
	}
}

func TestCachedBrowsingNeverFetchesInventoryOrScoresPrimary(t *testing.T) {
	s, api := newDispatcharrTestServer(t, true)
	var primary atomic.Int32
	s.matcher = func(context.Context, string, string, []dispatcharr.MatchChannel, []dispatcharr.Stream, map[string]dispatcharr.Decision) (dispatcharr.CandidateSet, string, error) {
		primary.Add(1)
		return dispatcharr.CandidateSet{}, "fixture", nil
	}
	w := httptest.NewRecorder()
	s.handleReview(w, httptest.NewRequest("GET", "/review?refresh=true", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, path := range []string{"/review", "/review?limit=1", "/review?limit=5000&recoverValidation=true"} {
		w = httptest.NewRecorder()
		s.handleReview(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	var union atomic.Int32
	s.cache.queueProjection = func() { union.Add(1) }
	for i := 0; i < 3; i++ {
		s.handleSupplementalImpact(httptest.NewRecorder(), httptest.NewRequest("GET", "/impact", nil))
	}
	if primary.Load() != 1 || api.streamCalls != 1 || union.Load() != 0 {
		t.Fatalf("observations started work: primary=%d inventory=%d union=%d", primary.Load(), api.streamCalls, union.Load())
	}
}

// A choice can alter another proposal on the same channel. Never carry an
// earlier empty/count witness across either Confirm or Deny, even in a burst.
func TestQueueEvidenceSameChannelConfirmDenyUsesCurrentFullUnion(t *testing.T) {
	for _, decision := range []string{"confirmed", "denied"} {
		t.Run(decision, func(t *testing.T) {
			s, _ := supplementalServerFixture(t)
			api := s.client.(*fakeDispatcharrAPI)
			api.streams = append(api.streams, dispatcharr.Stream{ID: 7, M3UAccountID: 3, Name: "US| Two Network FHD", GroupName: "US| Entertainment"})
			build, ok := s.buildReview(httptest.NewRecorder(), httptest.NewRequest("GET", "/review", nil), true)
			if !ok {
				t.Fatal("fixture capture")
			}
			view := build.response
			same := []supplementalGroup{}
			target := view.Supplemental.Candidates[0].ChannelID
			for _, g := range view.Supplemental.Candidates {
				if g.ChannelID == target {
					same = append(same, g)
				}
			}
			if len(same) < 2 {
				t.Fatalf("fixture needs same-channel alternatives, got %d", len(same))
			}
			fetches := api.streamCalls
			var projected atomic.Int32
			s.cache.queueProjection = func() { projected.Add(1) }
			for _, group := range same[:2] {
				body := supplementalSaveBody(view, group)
				body["decision"] = decision
				if w := supplementalRequest(t, s, "POST", "/decision", body); w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
				before := projected.Load()
				if s.finalCheckQueueClear(context.Background(), 0) {
					t.Fatal("same-channel save hid other current/off-page offers")
				}
				if projected.Load() != before+1 {
					t.Fatal("changed generation did not use a full fallback")
				}
				if s.finalCheckQueueClear(context.Background(), 0) || projected.Load() != before+1 {
					t.Fatal("same-generation gate failed to coalesce")
				}
				next, valid := s.buildReview(httptest.NewRecorder(), httptest.NewRequest("GET", "/review?limit=1", nil), false)
				if !valid {
					t.Fatal("cached admission")
				}
				view = next.response
			}
			if api.streamCalls != fetches {
				t.Fatal("decision or gate fetched inventory")
			}
		})
	}
}

func TestQueueEvidenceCompletedImpactCanExposeCardsWithoutSave(t *testing.T) {
	s, _ := supplementalServerFixture(t)
	api := s.client.(*fakeDispatcharrAPI)
	api.streams = []dispatcharr.Stream{{ID: 91, M3UAccountID: 3, Name: "Unrelated Feed", GroupName: "US | Misc"}}
	if _, ok := s.buildReview(httptest.NewRecorder(), httptest.NewRequest("GET", "/review", nil), true); !ok {
		t.Fatal("capture")
	}
	var projections atomic.Int32
	s.cache.queueProjection = func() { projections.Add(1) }
	if !s.finalCheckQueueClear(context.Background(), 0) {
		t.Fatal("expected empty")
	}
	job := &supplementalImpactJob{inputs: s.lineup.reviewInputsRevision(), snapshot: snapshotIdentity(s.snapshot), connection: s.snapshot.dispatcharrFingerprint, response: supplementalImpactResponse{State: "complete", Fingerprint: "new-effects", Rows: []supplementalImpactRow{{ChannelID: "1001", Extra: []supplementalImpactPhysical{{Name: "Unrelated Feed", AccountID: 3, StreamID: 91}}}}}}
	s.impactMu.Lock()
	s.impactCompleted = job
	s.impactMu.Unlock()
	if s.finalCheckQueueClear(context.Background(), 0) || s.impactResponse().State != "waiting-cards" || projections.Load() != 2 {
		t.Fatal("completed comparison inherited an earlier empty proof")
	}
}

// Canonical composition tests use the same deterministic seams as review tests.
func (s *dispatcharrServer) setCanonicalQueueFixtureHooks(beforePublish, beforeSupplemental, project func()) {
	s.cache.beforeCanonicalPublish = beforePublish
	s.cache.beforeImpactInstall = beforeSupplemental
	s.cache.queueProjection = project
}
