package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestCanonicalPhaseSupersededByWorkflowDoesNotStartSupplemental(t *testing.T) {
	for _, label := range []string{"default", "saved"} {
		t.Run(label, func(t *testing.T) {
			s, queue, counter, _ := canonicalEmptyQueueFixture(t)
			cfg, _, _ := s.lineup.store.Get()
			if label == "saved" {
				draft, _ := canonicalNames(t, s)
				channel := draft.Channels[0]
				body, _ := json.Marshal(map[string]any{
					"channelId": channel.ID, "sourceFingerprint": cfg.Fingerprint(),
					"customName": channel.Name, "customNameIdentity": channel.NameIdentity(),
				})
				r := httptest.NewRequest(http.MethodPost, "/api/lineuparr/channel", bytes.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				s.lineup.handleChannel(w, r)
				if w.Code != http.StatusOK {
					t.Fatalf("save label: %d %s", w.Code, w.Body.String())
				}
			}

			var once sync.Once
			posted := make(chan int, 1)
			queue.setCanonicalQueueFixtureHooks(func() {
				once.Do(func() {
					body, _ := json.Marshal(map[string]string{"action": "complete-tmdb", "sourceFingerprint": cfg.Fingerprint()})
					req := httptest.NewRequest(http.MethodPost, "/api/lineuparr/workflow", bytes.NewReader(body))
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					s.observeReviewMutations(http.HandlerFunc(s.lineup.handleWorkflow)).ServeHTTP(w, req)
					posted <- w.Code
				})
			}, nil, func() { counter.projected.Add(1) })
			s.startImpactCoordinator(context.Background())
			defer s.stopImpactCoordinator()
			s.signalImpact()
			select {
			case status := <-posted:
				if status != http.StatusOK {
					t.Fatalf("workflow POST %d", status)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("canonical worker did not attempt publication")
			}

			awaitCanonicalPhaseState(t, s, "stale")
			s.reviewMu.RLock()
			proof := s.canonical
			s.reviewMu.RUnlock()
			if proof != nil || counter.canonical.Load() != 1 || counter.supplemental.Load() != 0 {
				t.Fatal("the superseded phase published or started supplemental work")
			}
			t.Logf("after workflow drift: canonical=%d supplemental=%d", counter.canonical.Load(), counter.supplemental.Load())
			w := supplementalRequest(t, s, http.MethodPost, "/supplemental-impact", map[string]any{})
			if w.Code != http.StatusAccepted {
				t.Fatalf("Final check: %d %s", w.Code, w.Body.String())
			}
			awaitCanonicalPhaseState(t, s, "waiting-cards")
			view, ok := s.buildReview(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/review", nil), false)
			if !ok || view.response.CandidateCount != 1 || counter.canonical.Load() != 2 || counter.supplemental.Load() != 0 {
				t.Fatalf("explicit retry lost a canonical offer: cards=%d canonical=%d supplemental=%d", view.response.CandidateCount, counter.canonical.Load(), counter.supplemental.Load())
			}
		})
	}
}

// These schedules invoke the real consumer twice under the race detector.
func awaitCanonicalPhaseState(t *testing.T, s *dispatcharrServer, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := s.impactResponse().State
		if got == want {
			return
		}
		switch got {
		case "complete", "failed", "stale", "refresh-required", "waiting-cards":
			t.Fatalf("expected canonical phase status %s, got terminal status %s", want, got)
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected canonical phase status %s, last status %s", want, got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
