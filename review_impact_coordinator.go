package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/daniel-widrick/GraceNoteScraper/internal/applog"
)

// One server-owned worker coalesces changes. The signal is cheap and may only be
// sent after a successful durable write/publication, with all save locks released.
func (s *dispatcharrServer) startImpactCoordinator(ctx context.Context) {
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	if s.impactSignal != nil {
		return
	}
	s.impactContext, s.impactStop = context.WithCancel(ctx)
	s.impactSignal = make(chan struct{}, 1)
	s.impactStopped = make(chan struct{})
	go s.coordinateImpact(s.impactContext, s.impactSignal, s.impactStopped)
}

type impactRequest uint8

const (
	backgroundImpact impactRequest = iota
	decisionImpact
	explicitImpact
)

func (s *dispatcharrServer) signalImpact()         { s.requestImpact(backgroundImpact) }
func (s *dispatcharrServer) signalDecisionImpact() { s.requestImpact(decisionImpact) }
func (s *dispatcharrServer) recoverImpact()        { s.requestImpact(explicitImpact) }

// Undo already changed the durable choice. Discard obsolete validation work
// without starting another comparison; a later Confirm/Deny or explicit check
// can claim the next run.
func (s *dispatcharrServer) deferImpactAfterUndo() {
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	s.impactDirty++
	s.cache.impactDecisionRevision = 0
	s.cache.impactRecoveryGate = nil
	if s.cache.impactPhaseCancel != nil {
		s.cache.impactPhaseCancel()
	}
	s.impactLifecycle = "check-needed"
	if s.impact != nil && s.impact.response.State == "running" && s.impact.cancel != nil {
		s.impact.cancel()
	}
}

func (s *dispatcharrServer) requestImpact(request impactRequest) {
	// Read owner tokens before the scheduler mutex, preserving save lock order.
	inputs := s.lineup.reviewInputsRevision()
	state := s.lineup.builder.ReviewStateToken()
	inventory := s.inventoryObservationToken()
	conn, _ := s.config.Get()
	s.reviewMu.RLock()
	snapshot := snapshotIdentity(s.snapshot)
	s.reviewMu.RUnlock()
	key := supplementalHash([]any{configurationToken(inputs.config), fmt.Sprintf("%p", inputs.guide), inputs.policy, inputs.index, inputs.tmdb, inputs.choices, state, s.lineup.builder.ExportNameToken(), inventory, snapshot, conn.Fingerprint()})
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	if s.impactSignal == nil || s.impactContext.Err() != nil {
		return
	}
	if s.impactLifecycle == "check-needed" && request == backgroundImpact {
		return
	}
	if request != explicitImpact && s.impactLifecycle != "check-needed" && s.impactRequestedKey == key {
		return
	}
	if s.cache.impactPhaseCancel != nil {
		s.cache.impactPhaseCancel()
	}
	s.cache.impactRecoveryGate = nil
	s.cache.impactDecisionRevision = 0
	if request == decisionImpact {
		s.cache.impactDecisionRevision = s.impactDirty + 1
	}
	s.impactRequestedKey = key
	s.impactDirty++
	s.impactLifecycle = "queued"
	if s.impact != nil && s.impact.response.State == "running" {
		s.impact.cancel()
	}
	select {
	case s.impactSignal <- struct{}{}:
	default:
	}
}
func (s *dispatcharrServer) interruptImpact() {
	s.impactMu.Lock()
	job := s.impact
	if job != nil && job.cancel != nil {
		job.cancel()
	}
	s.impactMu.Unlock()
	if job != nil && job.done != nil {
		<-job.done
	}
}
func (s *dispatcharrServer) stopImpactCoordinator() {
	s.impactMu.Lock()
	stop, done := s.impactStop, s.impactStopped
	s.impactMu.Unlock()
	if stop != nil {
		stop()
	}
	s.interruptImpact()
	if done != nil {
		<-done
	}
}
func (s *dispatcharrServer) coordinateImpact(ctx context.Context, signal <-chan struct{}, stopped chan<- struct{}) {
	defer close(stopped)
	var revision uint64
	var baseline impactRetryInput
	var retryPending bool
	var phase string
	for {
		var replay *reviewQueueGeneration
		if retryPending {
			replay = s.retryWorkflowOnlyImpact(ctx, revision, baseline)
			retryPending = false
		}
		if replay == nil {
			if baseline.withoutWorkflow != "" {
				s.logIncompleteDecisionCheck(ctx, revision, phase)
			}
			baseline = impactRetryInput{}
			select {
			case <-ctx.Done():
				return
			case <-signal:
			}
			// Quiet period resets on every mutation, bounding a burst to one preparation.
			timer := time.NewTimer(750 * time.Millisecond)
		quiet:
			for {
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-signal:
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(750 * time.Millisecond)
				case <-timer.C:
					break quiet
				}
			}
			if before := s.cache.beforeImpactAdmission; before != nil {
				before()
			}
			s.impactMu.Lock()
			// A buffered wake can describe the revision already sampled after
			// the quiet period. Only a newly queued revision gets an attempt.
			if s.impactDirty == revision || s.impactLifecycle != "queued" {
				s.impactMu.Unlock()
				continue
			}
			revision = s.impactDirty
			fromDecision := s.cache.impactDecisionRevision == revision
			s.impactMu.Unlock()
			if fromDecision && s.canCheckQueue(ctx, revision) {
				baseline = s.captureImpactRetryInput()
				retryPending = true
			}
		}
		phase = "queue"
		if !s.finalCheckQueueClearFrom(ctx, revision, replay) {
			continue
		}
		phase = "canonical"
		s.impactMu.Lock()
		if s.impactLifecycle == "check-needed" || s.impactDirty != revision {
			s.impactMu.Unlock()
			continue
		}
		phaseContext, phaseCancel := context.WithCancel(ctx)
		s.cache.impactPhaseCancel = phaseCancel
		s.cache.impactPhaseContext = phaseContext
		s.impactLifecycle = "preparing"
		s.impactMu.Unlock()
		for attempt := 0; attempt < 2; attempt++ {
			phase = "queue"
			// The canonical pass can itself expose new actionable cards.
			if !s.finalCheckQueueClear(ctx, revision) {
				break
			}
			phase = "supplemental"
			// Primary refresh owns its own flag. Background preparation never
			// reserves refreshMu, so a slow draft cannot reject a user Refresh.

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/background-validation", nil).WithContext(s.withImpactGate(phaseContext, revision))
			requiresRefresh := s.startSupplementalImpact(recorder, request, true)
			state := ""
			if recorder.Code >= 400 {
				state = "failed"
				if recorder.Code == http.StatusConflict {
					state = "stale"
					if requiresRefresh || !s.currentImpactCaptureAvailable() {
						state = "refresh-required"
					}
				}
			}
			var prepared supplementalImpactResponse
			_ = json.Unmarshal(recorder.Body.Bytes(), &prepared)
			s.impactMu.Lock()
			job := s.impact
			if s.impactDirty != revision {
				s.impactMu.Unlock()
				break
			}
			s.impactLifecycle = ""
			if state != "" {
				s.impactLifecycle = state
				job = &supplementalImpactJob{response: supplementalImpactResponse{State: state}}
				s.impact = job
			} else if prepared.State == "idle" {
				s.impact = &supplementalImpactJob{response: prepared}
				s.impactCompleted = nil
				job = s.impact
			}
			s.impactMu.Unlock()
			if job != nil && job.done != nil {
				select {
				case <-ctx.Done():
					s.interruptImpact()
					return
				case <-job.done:
				}
			}
			s.impactMu.Lock()
			changed := s.impactDirty != revision
			failed := job != nil && job.response.State == "failed"
			s.impactMu.Unlock()
			if changed || !failed || attempt == 1 {
				break
			}
			// One transient retry; polling can never create an infinite retry loop.
			select {
			case <-ctx.Done():
				return
			case <-time.After(750 * time.Millisecond):
			}
		}
		s.finishImpactPhase(phaseContext)
	}
}

type impactRetryInput struct {
	generation      reviewQueueGeneration
	withoutWorkflow string
}

func (s *dispatcharrServer) captureImpactRetryInput() impactRetryInput {
	var evidence impactRetryInput
	evidence.generation = s.queueGenerationWithState(func() string {
		strict, withoutWorkflow := s.lineup.builder.ReviewImpactRetryTokens()
		evidence.withoutWorkflow = withoutWorkflow
		return strict
	})
	return evidence
}

// Only a still-current decision may retry a stale attempt. Compare everything
// except workflow progress, then start over with both real empty-queue gates.
func (s *dispatcharrServer) retryWorkflowOnlyImpact(ctx context.Context, revision uint64, baseline impactRetryInput) *reviewQueueGeneration {
	s.impactMu.Lock()
	stale := ctx.Err() == nil && s.impactDirty == revision && s.cache.impactDecisionRevision == revision &&
		s.impactRefreshes == 0 && s.impactStatusLocked() == "stale"
	gate := s.cache.impactRecoveryGate
	s.impactMu.Unlock()
	if !stale {
		return nil
	}
	current := s.captureImpactRetryInput()
	expected := baseline.generation
	if gate != nil && gate.revision == revision && gate.generation.state == expected.state {
		expected.snapshot = gate.generation.snapshot
		expected.canonical = gate.generation.canonical
	}
	if expected.state == current.generation.state || baseline.withoutWorkflow != current.withoutWorkflow {
		return nil
	}
	expected.state = current.generation.state
	if expected != current.generation || !s.currentImpactCaptureAvailable() {
		return nil
	}
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	if ctx.Err() != nil || s.impactDirty != revision || s.cache.impactDecisionRevision != revision ||
		s.impactRefreshes != 0 || s.impactStatusLocked() != "stale" {
		return nil
	}
	s.cache.impactGate = nil
	s.cache.impactRecoveryGate = nil
	s.cache.impactDecisionRevision = 0
	s.impactLifecycle = "checking-queue"
	return &current.generation
}

func (s *dispatcharrServer) impactStatusLocked() string {
	if s.impactLifecycle != "" {
		return s.impactLifecycle
	}
	if s.impact != nil {
		return s.impact.response.State
	}
	return ""
}

func (s *dispatcharrServer) logIncompleteDecisionCheck(ctx context.Context, revision uint64, phase string) {
	s.impactMu.Lock()
	state := s.impactStatusLocked()
	current := ctx.Err() == nil && s.impactDirty == revision
	s.impactMu.Unlock()
	if current && (state == "stale" || state == "failed" || state == "cancelled") {
		applog.Warnf("Step 6 automatic validation stopped: phase=%s status=%s", phase, state)
	}
}

// The displayed page is only a prefix. Check the total over the captured
// review, fence saves/Undo/refresh, and leave validation dormant while any
// actionable cards remain. An ordinary GET still cannot enqueue a check.
func (s *dispatcharrServer) finalCheckQueueClear(ctx context.Context, revision uint64) bool {
	return s.finalCheckQueueClearFrom(ctx, revision, nil)
}

func (s *dispatcharrServer) finalCheckQueueClearFrom(ctx context.Context, revision uint64, replay *reviewQueueGeneration) bool {
	// Check both before waiting for the fallback lock and after acquiring it.
	// A superseded waiter has no reason to project the full queue.
	if !s.canCheckQueue(ctx, revision) {
		return false
	}
	s.cache.queueMu.Lock()
	defer s.cache.queueMu.Unlock()
	if !s.canCheckQueue(ctx, revision) {
		return false
	}
	generation := s.queueGeneration()
	if replay != nil && generation != *replay {
		s.settleAbandonedQueueCheck(ctx, revision)
		return false
	}
	s.impactMu.Lock()
	handoff := s.cache.canonicalHandoff
	s.impactMu.Unlock()
	if handoff != nil && handoff.revision == revision && handoff.generation != generation {
		s.settleAbandonedQueueCheck(ctx, revision)
		return false
	}
	w := httptest.NewRecorder()
	var response dispatcharrReviewResponse
	ok := false
	if evidence := s.cache.queueEvidence; evidence != nil && evidence.generation == generation {
		response, ok = evidence.response, true
	} else {
		if !s.canCheckQueue(ctx, revision) {
			return false
		}
		r := httptest.NewRequest(http.MethodGet, "/review?limit=1", nil).WithContext(ctx)
		build, built := s.buildReviewMode(w, r, false, true)
		response, ok = build.response, built
		if ok && generation == s.queueGeneration() {
			s.cache.queueEvidence = &reviewQueueEvidence{generation, queueEvidenceResponse(response)}
		}
	}
	if generation != s.queueGeneration() {
		s.settleAbandonedQueueCheck(ctx, revision)
		return false
	}
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	if s.impactDirty != revision || s.impactLifecycle == "check-needed" || ctx.Err() != nil {
		return false
	}
	switch {
	case !ok && w.Code != http.StatusConflict:
		s.impactLifecycle = "failed"
	case !ok || s.impactRefreshes != 0 || response.ReviewStatus != "current" || !response.Supplemental.Complete:
		s.impactLifecycle = "refresh-required"
	case response.CandidateCount != 0:
		s.impactLifecycle = "waiting-cards"
	default:
		s.cache.impactGate = &impactQueueGate{revision: revision, generation: generation}
		s.impactLifecycle = "preparing"
		return true
	}
	return false
}

func (s *dispatcharrServer) canCheckQueue(ctx context.Context, revision uint64) bool {
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	if ctx.Err() != nil || s.impactDirty != revision || s.impactLifecycle == "check-needed" {
		return false
	}
	if s.impactRefreshes != 0 {
		s.impactLifecycle = "refresh-required"
		return false
	}
	return true
}

// Input-only mutations may supersede a projection without sending another
// signal. Retire just the current active status and allow explicit Final check.
func (s *dispatcharrServer) settleAbandonedQueueCheck(ctx context.Context, revision uint64) {
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	if ctx.Err() == nil && s.impactDirty == revision &&
		(s.impactLifecycle == "queued" || s.impactLifecycle == "preparing" || s.impactLifecycle == "checking-queue") {
		s.impactLifecycle = "stale"
	}
}

// Observe successful mutating handlers once they have released their own locks.
// A read/status/refill/export GET cannot schedule validation.
type reviewMutationResponse struct {
	http.ResponseWriter
	status int
}

func (w *reviewMutationResponse) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *reviewMutationResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(data)
}
func (s *dispatcharrServer) observeReviewMutations(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !reviewMutationInvalidates(r.Method, r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		observed := &reviewMutationResponse{ResponseWriter: w}
		next.ServeHTTP(observed, r)
		if observed.status >= 200 && observed.status < 300 {
			s.signalImpact()
		}
	})
}

// Primary refresh takes priority even between an obsolete child exiting and a
// pending replacement preparing. Count concurrent attempts until each returns.
func (s *dispatcharrServer) beginImpactRefresh() {
	s.impactMu.Lock()
	s.impactRefreshes++
	s.impactMu.Unlock()
	s.interruptImpact()
}
func (s *dispatcharrServer) endImpactRefresh() {
	s.impactMu.Lock()
	s.impactRefreshes--
	resume := s.impactRefreshes == 0
	s.impactMu.Unlock()
	if resume {
		s.recoverImpact()
	}
}
