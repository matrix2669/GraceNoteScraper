package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
)

func TestRefreshAndFinalDecisionShareImpactKey(t *testing.T) {
	for _, scenario := range []string{"refresh-first", "decision-first", "running-drift", "running-success", "settled-drift", "settled-success"} {
		t.Run(scenario, func(t *testing.T) {
			s, api, _ := lastChoiceRecoveryFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			type barrier struct{ reached, resume chan struct{} }
			newBarrier := func() barrier { return barrier{make(chan struct{}), make(chan struct{})} }
			refresh, decision, worker := newBarrier(), newBarrier(), newBarrier()
			hold := func(b barrier) {
				close(b.reached)
				select {
				case <-b.resume:
				case <-ctx.Done():
				}
			}
			wait := func(ch <-chan struct{}) {
				t.Helper()
				select {
				case <-ch:
				case <-time.After(8 * time.Second):
					t.Fatal("fixture barrier not reached")
				}
			}
			queued := scenario == "refresh-first" || scenario == "decision-first"
			drift := scenario == "running-drift" || scenario == "settled-drift"
			s.cache.impactRequestKeyFixture = func(request impactRequest, key string) {
				switch {
				case request == backgroundImpact && key == "":
					// Wait for the real Confirm to commit before sampling the
					// Refresh notification's saved-state key.
					hold(refresh)
				case request == decisionImpact && key != "":
					hold(decision)
				}
			}
			admit := make(chan struct{})
			sampled := newBarrier()
			var admissions atomic.Int32
			s.cache.beforeImpactAdmission = func() {
				select {
				case <-admit:
				case <-ctx.Done():
				}
				if scenario == "settled-drift" && admissions.Add(1) == 2 {
					hold(sampled)
				}
			}
			writeWorkflow := func() {
				if code := completeTMDBDuringReview(s); code != http.StatusOK {
					t.Errorf("workflow POST: %d", code)
				}
			}
			var installs, starts atomic.Int32
			s.cache.beforeImpactInstall = func() {
				if installs.Add(1) == 1 && queued {
					writeWorkflow()
				}
			}
			s.impactRunner = func(runCtx context.Context, request dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
				if starts.Add(1) == 1 && !queued {
					hold(worker)
					if err := runCtx.Err(); err != nil {
						t.Errorf("same-key decision cancelled the active worker: %v", err)
						return dispatcharr.ImpactResult{}, err
					}
					if drift {
						writeWorkflow()
					}
				}
				return lastChoiceMatchedAliases(request)
			}
			s.startImpactCoordinator(ctx)
			defer func() { cancel(); s.stopImpactCoordinator() }()

			refreshDone := make(chan int, 1)
			go func() {
				w := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodGet, "/api/lineuparr/dispatcharr/review?refresh=true", nil)
				s.handleReview(w, r)
				refreshDone <- w.Code
			}()
			wait(refresh.reached)
			fetches := api.streamCalls
			view := lastChoiceReview(t, s)
			if view.CandidateCount != 1 || view.ReviewStatus != "current" {
				t.Fatal("expected one current card on the refreshed capture")
			}
			choice := supplementalSaveBody(view, view.Supplemental.Candidates[0])
			decisionDone := make(chan int, 1)
			go func() {
				w := supplementalRequest(t, s, http.MethodPost, "/api/lineuparr/dispatcharr/decision", choice)
				decisionDone <- w.Code
			}()
			wait(decision.reached)
			release := func(b barrier, result <-chan int) {
				t.Helper()
				close(b.resume)
				select {
				case code := <-result:
					if code != http.StatusOK {
						t.Fatalf("request returned %d", code)
					}
				case <-time.After(8 * time.Second):
					t.Fatal("request did not return")
				}
			}
			if scenario == "decision-first" {
				release(decision, decisionDone)
				release(refresh, refreshDone)
			} else {
				release(refresh, refreshDone)
			}
			s.impactMu.Lock()
			revision := s.impactDirty
			s.impactMu.Unlock()
			if !queued {
				close(admit)
			}

			wantInstalls, wantStarts := int32(2), int32(1)
			switch scenario {
			case "refresh-first", "decision-first":
				if scenario == "refresh-first" {
					release(decision, decisionDone)
				}
			case "running-drift", "running-success":
				wait(worker.reached)
				release(decision, decisionDone)
				if drift {
					wantStarts = 2
				} else {
					wantInstalls = 1
				}
				close(worker.resume)
			case "settled-drift", "settled-success":
				wait(worker.reached)
				close(worker.resume)
				if drift {
					wantStarts = 2
					waitLastChoiceState(t, s, "stale")
					// An ordinary pulse makes the coordinator enter the
					// next admission only after the stale attempt retired.
					s.impactMu.Lock()
					s.wakeImpactLocked()
					s.impactMu.Unlock()
					wait(sampled.reached)
					release(decision, decisionDone)
					s.impactMu.Lock()
					wakes := len(s.impactSignal)
					s.impactMu.Unlock()
					if wakes != 1 {
						t.Fatalf("late decision did not wake its stale revision: %d notifications", wakes)
					}
					close(sampled.resume)
				} else {
					wantInstalls = 1
					waitLastChoiceState(t, s, "complete")
					release(decision, decisionDone)
				}
			}
			s.impactMu.Lock()
			current, granted := s.impactDirty, s.cache.impactDecisionRevision
			s.impactMu.Unlock()
			if current != revision {
				t.Fatalf("same-key notification changed revision %d to %d", revision, current)
			}
			if queued {
				close(admit)
			}
			status := waitLastChoiceState(t, s, "complete")
			t.Logf("both handlers=200 revision=%d grant-at-observation=%d installs=%d starts=%d extra inventory fetches=%d",
				revision, granted, installs.Load(), starts.Load(), api.streamCalls-fetches)
			if status.Unresolved || status.FindingsStale || installs.Load() != wantInstalls || starts.Load() != wantStarts || api.streamCalls != fetches {
				t.Fatalf("unexpected impact result: state=%s installs=%d starts=%d", status.State, installs.Load(), starts.Load())
			}
		})
	}
}
