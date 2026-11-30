package main

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
)

func TestImpactAdmitsLastDecisionRevisionOnce(t *testing.T) {
	for _, failure := range []string{"workflow-drift", "worker-error"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := supplementalServerFixture(t)
			api := s.client.(*fakeDispatcharrAPI)
			fetches := api.streamCalls
			const decisionPath = "/api/lineuparr/dispatcharr/decision"
			choice := func(view dispatcharrReviewResponse) map[string]string {
				t.Helper()
				item := view.ReviewItems[0].(map[string]any)
				key := item["key"].(string)
				return map[string]string{"key": key, "operation": view.DecisionTokens[key], "decision": "confirmed"}
			}
			confirm := func(body map[string]string) {
				t.Helper()
				w := supplementalRequest(t, s, http.MethodPost, decisionPath, body)
				if w.Code != http.StatusOK {
					t.Fatalf("Confirm: %d %s", w.Code, w.Body.String())
				}
			}
			view := lastChoiceReview(t, s)
			for view.CandidateCount > 2 {
				confirm(choice(view))
				view = lastChoiceReview(t, s)
			}
			if view.CandidateCount != 2 {
				t.Fatalf("expected two final cards, got %d", view.CandidateCount)
			}

			var installs, starts atomic.Int32
			s.cache.beforeImpactInstall = func() {
				if installs.Add(1) <= 2 && failure == "workflow-drift" {
					if code := completeTMDBDuringReview(s); code != http.StatusOK {
						t.Errorf("workflow: %d", code)
					}
				}
			}
			s.impactRunner = func(_ context.Context, request dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
				if starts.Add(1) <= 2 && failure == "worker-error" {
					return dispatcharr.ImpactResult{}, errors.New("fixture consumer failure")
				}
				return lastChoiceMatchedAliases(request)
			}

			// Pause just after each quiet period, before the scheduler samples
			// the revision. The durable final Confirm is sent into that gap.
			ctx, cancel := context.WithCancel(t.Context())
			debounced := make(chan chan struct{})
			s.cache.beforeImpactAdmission = func() {
				resume := make(chan struct{})
				select {
				case debounced <- resume:
				case <-ctx.Done():
					return
				}
				select {
				case <-resume:
				case <-ctx.Done():
				}
			}
			pause := func() chan struct{} {
				t.Helper()
				select {
				case resume := <-debounced:
					return resume
				case <-time.After(8 * time.Second):
					t.Fatal("coordinator did not reach the revision sample")
					return nil
				}
			}
			s.startImpactCoordinator(ctx)
			defer func() {
				cancel()
				s.stopImpactCoordinator()
			}()
			confirm(choice(view))
			view = lastChoiceReview(t, s)
			if view.CandidateCount != 1 {
				t.Fatalf("expected one last card, got %d", view.CandidateCount)
			}
			resume := pause()
			finalChoice := choice(view)
			confirm(finalChoice)
			s.impactMu.Lock()
			revision, buffered := s.impactDirty, len(s.impactSignal)
			s.impactMu.Unlock()
			if revision != 2 || buffered != 1 {
				t.Fatalf("expected buffered final Confirm before sampling: revision=%d wakes=%d", revision, buffered)
			}
			close(resume)

			resume = pause() // The leftover real wake, after both allowed attempts.
			// A raw wake with no new revision is a barrier. When it reaches the
			// hook we know the previous wake had its chance to schedule work.
			s.impactMu.Lock()
			select {
			case s.impactSignal <- struct{}{}:
			default:
			}
			s.impactMu.Unlock()
			close(resume)
			resume = pause()

			wantState, wantStarts := "stale", int32(0)
			if failure == "worker-error" {
				wantState, wantStarts = "failed", 2
			}
			state := s.impactResponse().State
			t.Logf("revision=%d duplicate settled %s, installs=%d starts=%d extra inventory fetches=%d", revision, state, installs.Load(), starts.Load(), api.streamCalls-fetches)
			if installs.Load() != 2 || starts.Load() != wantStarts || state != wantState || api.streamCalls != fetches {
				t.Fatal("obsolete wake bypassed the retry budget")
			}

			if failure == "workflow-drift" {
				w := supplementalRequest(t, s, http.MethodPost, "/api/lineuparr/dispatcharr/supplemental-impact", map[string]any{})
				if w.Code != http.StatusAccepted {
					t.Fatalf("Final check: %d %s", w.Code, w.Body.String())
				}
			} else {
				w := supplementalRequest(t, s, http.MethodDelete, decisionPath, map[string]string{"key": finalChoice["key"]})
				if w.Code != http.StatusOK || s.impactResponse().State != "check-needed" {
					t.Fatalf("Undo did not defer validation: %d %s", w.Code, w.Body.String())
				}
				restored := lastChoiceReview(t, s)
				if restored.CandidateCount != 1 {
					t.Fatalf("Undo restored %d cards", restored.CandidateCount)
				}
				confirm(choice(restored))
			}
			s.impactMu.Lock()
			nextRevision := s.impactDirty
			s.impactMu.Unlock()
			wantRevision := revision + 1
			if failure == "worker-error" {
				wantRevision++ // Undo retires the old revision before the new Confirm.
			}
			if nextRevision != wantRevision {
				t.Fatalf("new intent revision=%d, want %d", nextRevision, wantRevision)
			}
			close(resume)
			waitLastChoiceState(t, s, "complete")
			t.Logf("new intent completed, installs=%d starts=%d extra inventory fetches=%d", installs.Load(), starts.Load(), api.streamCalls-fetches)
			if installs.Load() != 3 || starts.Load() != wantStarts+1 || api.streamCalls != fetches {
				t.Fatal("new intent did not schedule exactly one check")
			}
		})
	}
}
