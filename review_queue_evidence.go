package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"

	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

// Keep the queue/scheduler extension in its owning file, independent of peer
// server fields on peer owners. It is embedded in the stream cache.
type reviewQueueState struct {
	queueMu                  sync.Mutex
	queueEvidence            *reviewQueueEvidence
	queueProjection          func()                      // actual full union projection instrumentation
	beforeImpactPublish      func(context.CancelFunc)    // deterministic completion fixture seam
	beforeImpactInstall      func()                      // deterministic gate-to-install fixture seam
	beforeImpactAdmission    func()                      // deterministic debounce-to-admission fixture seam
	impactGate               *impactQueueGate            // guarded by impactMu
	impactPhaseCancel        context.CancelFunc          // guarded by impactMu
	impactPhaseContext       context.Context             // guarded by impactMu
	impactRequestKeyFixture  func(impactRequest, string) // fixture seam before and after key capture
	impactPromotableRevision uint64                      // guarded by impactMu
	impactDecisionRevision   uint64                      // guarded by impactMu
	impactRecoveryGate       *impactQueueGate            // guarded by impactMu, never an empty-queue lease
	canonicalHandoff         *impactQueueGate            // guarded by impactMu
	beforeCanonicalPublish   func()                      // deterministic publication fixture seam
}

// Evidence comes only from a successful full primary/supplemental union. The
// visible prefix, admission tokens and historical counts never establish zero.
// Every save invalidates this identity; cross-save witness reuse is deliberately
// excluded because aliases can affect other cards on the same channel.
type reviewQueueGeneration struct {
	inputs                          reviewInputsRevision
	state, exportNames              string
	connection, snapshot, inventory string
	canonical                       any // an immutable, comparable proof identity
	reset                           uint64
	impact                          *supplementalImpactJob
}

type reviewQueueEvidence struct {
	generation reviewQueueGeneration
	response   dispatcharrReviewResponse
}

func (s *dispatcharrServer) queueGeneration() reviewQueueGeneration {
	return s.queueGenerationWithState(s.lineup.builder.ReviewStateToken)
}

func (s *dispatcharrServer) queueGenerationWithState(reviewState func() string) reviewQueueGeneration {
	inputs := s.lineup.reviewInputsRevision()
	state := reviewState()
	names := s.lineup.builder.ExportNameToken()
	reset := s.lineup.builder.ResetGeneration()
	conn, connected := s.config.Get()
	generation := reviewQueueGeneration{inputs: inputs, state: state, exportNames: names, reset: reset}
	if connected {
		generation.connection = conn.Fingerprint()
	}
	s.reviewMu.RLock()
	defer s.reviewMu.RUnlock()
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	generation.snapshot = snapshotIdentity(s.snapshot)
	generation.inventory = s.cache.observationTokenLocked()
	generation.canonical = s.currentCanonicalQueueProofLocked()
	generation.impact = s.queueImpactLocked()
	return generation
}

// The canonical owner exposes the immutable proof through this narrow seam.
// A new proof may expose leads even when the scored snapshot is unchanged.
func (s *dispatcharrServer) currentCanonicalQueueProofLocked() any {
	if canonical, ok := any(s).(interface{ canonicalQueueProofLocked() any }); ok {
		return canonical.canonicalQueueProofLocked()
	}
	return nil
}

// Caller holds impactMu. Completed job rows are immutable after publication.
func (s *dispatcharrServer) queueImpactLocked() *supplementalImpactJob {
	impact := s.impactCompleted
	if impact == nil {
		impact = s.impact
	}
	if impact != nil && impact.response.State != "complete" {
		return nil
	}
	return impact
}

func queueEvidenceResponse(response dispatcharrReviewResponse) dispatcharrReviewResponse {
	return dispatcharrReviewResponse{ReviewStatus: response.ReviewStatus, CandidateCount: response.CandidateCount, Supplemental: supplementalReview{Complete: response.Supplemental.Complete}}
}

func (s *dispatcharrServer) rememberQueueEvidence(generation reviewQueueGeneration, response dispatcharrReviewResponse) {
	if response.ReviewStatus != "current" || !response.Supplemental.Complete || !s.lineup.reusableEvidence() {
		return
	}
	s.cache.queueMu.Lock()
	defer s.cache.queueMu.Unlock()
	if generation == s.queueGeneration() {
		s.cache.queueEvidence = &reviewQueueEvidence{generation, queueEvidenceResponse(response)}
	}
}

// Decision POSTs signal exactly once in their durable handlers. DELETEs defer
// validation. Workflow progress, publication, address tests, scan scheduling and
// unrelated setup writes do not change matcher inputs. Actual asynchronous
// evidence changes remain guarded by their evidence tokens and need fresh review.
func reviewMutationInvalidates(method, path string) bool {
	if method != http.MethodPost && method != http.MethodDelete {
		return false
	}
	switch path {
	case "/api/setup/config", "/api/setup/provider",
		"/api/lineuparr/reset", "/api/lineuparr/channel", "/api/lineuparr/categories",
		"/api/lineuparr/approve-categories", "/api/lineuparr/remove-duplicates",
		"/api/lineuparr/restore-all", "/api/lineuparr/alias",
		"/api/lineuparr/dispatcharr/config", "/api/lineuparr/dispatcharr/affiliate-exclusions",
		"/api/lineuparr/dispatcharr/automatic-exclusions":
		return true
	}
	return false
}

type impactQueueGate struct {
	revision   uint64
	generation reviewQueueGeneration
}
type impactQueueGateKey struct{}

func (s *dispatcharrServer) withImpactGate(ctx context.Context, revision uint64) context.Context {
	s.impactMu.Lock()
	gate := s.cache.impactGate
	s.impactMu.Unlock()
	if gate == nil || gate.revision != revision {
		return ctx
	}
	return context.WithValue(ctx, impactQueueGateKey{}, *gate)
}
func (s *dispatcharrServer) impactGateCurrent(ctx context.Context) bool {
	gate, ok := ctx.Value(impactQueueGateKey{}).(impactQueueGate)
	if !ok || ctx.Err() != nil || gate.generation != s.queueGeneration() {
		return false
	}
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	return s.impactGateScheduledLocked(gate) && ctx.Err() == nil
}

func (s *dispatcharrServer) impactGateScheduledLocked(gate impactQueueGate) bool {
	return s.impactDirty == gate.revision && s.impactRefreshes == 0 && s.impactLifecycle != "check-needed"
}

// While holding the existing configuration, evidence, builder and review
// locks, recheck every mutable part of the original queue generation. The
// callback only installs prepared results while those locks remain held.
func (s *dispatcharrServer) whileImpactGate(ctx context.Context, action func() error) bool {
	gate, ok := ctx.Value(impactQueueGateKey{}).(impactQueueGate)
	if !ok || ctx.Err() != nil {
		return false
	}
	generation := gate.generation
	conn, connected := s.config.Get()
	if !connected || conn.Fingerprint() != generation.connection {
		return false
	}
	return s.saveWhileCurrent(conn, generation.inputs.config, func() error {
		return s.commitAdmittedDecision(reviewAdmission{inputs: generation.inputs}, func() error {
			return s.lineup.builder.WhileReviewValidation(generation.inputs.choices, generation.state, generation.exportNames, generation.reset, func() error {
				s.reviewMu.Lock()
				defer s.reviewMu.Unlock()
				s.cache.mu.Lock()
				defer s.cache.mu.Unlock()
				s.impactMu.Lock()
				defer s.impactMu.Unlock()
				if ctx.Err() != nil || !s.impactGateScheduledLocked(gate) ||
					generation.snapshot != snapshotIdentity(s.snapshot) ||
					generation.inventory != s.cache.observationTokenLocked() ||
					generation.canonical != s.currentCanonicalQueueProofLocked() ||
					generation.impact != s.queueImpactLocked() {
					return builder.ErrStaleReview
				}
				return action()
			})
		})
	}, httptest.NewRecorder())
}

// Called by the canonical owner at the original gate-to-worker handoff. The
// phase context cancels canonical work immediately when Undo defers the check.
func (s *dispatcharrServer) canonicalQueueLease(parent context.Context, revision uint64) (context.Context, func() bool, func(context.Context, reviewAdmission, string, string, func()) bool, func(bool) bool) {
	s.impactMu.Lock()
	phase := s.cache.impactPhaseContext
	s.impactMu.Unlock()
	if phase != nil {
		parent = phase
	}
	ctx := s.withImpactGate(parent, revision)
	gate, valid := ctx.Value(impactQueueGateKey{}).(impactQueueGate)
	successor := gate
	current := func() bool { return s.impactGateCurrent(ctx) }
	publish := func(runCtx context.Context, admission reviewAdmission, state, connection string, install func()) bool {
		if !valid || !gate.matchesWork(admission, state, connection) {
			return false
		}
		if s.cache.beforeCanonicalPublish != nil {
			s.cache.beforeCanonicalPublish()
		}
		return s.whileImpactGate(runCtx, func() error {
			install()
			// Only this worker's publication may replace its snapshot and
			// canonical proof in the generation passed to the second gate.
			successor.generation.snapshot = snapshotIdentity(s.snapshot)
			successor.generation.canonical = s.currentCanonicalQueueProofLocked()
			if s.canCaptureImpactRetryLocked(revision) {
				// Retain only a reference for retry eligibility. The second full
				// gate still has to establish its own empty proof.
				s.cache.impactRecoveryGate = &successor
			}
			return nil
		})
	}
	handoff := func(ready bool) (retained bool) {
		defer func() {
			if !retained && phase != nil {
				s.finishImpactPhase(phase)
			}
		}()
		if !ready || !valid || successor.generation != s.queueGeneration() {
			return false
		}
		s.impactMu.Lock()
		defer s.impactMu.Unlock()
		if ctx.Err() != nil || !s.impactGateScheduledLocked(gate) {
			return false
		}
		if phase != nil {
			s.cache.canonicalHandoff = &successor
		}
		return true
	}
	return ctx, current, publish, handoff
}

func (s *dispatcharrServer) finishImpactPhase(phase context.Context) {
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	if s.cache.impactPhaseContext != phase {
		return
	}
	s.cache.impactPhaseCancel()
	s.cache.impactPhaseCancel = nil
	s.cache.impactPhaseContext = nil
	s.cache.canonicalHandoff = nil
}

// A worker must prepare against the queue that admitted it as well as recheck
// the current state at publication.
func (gate impactQueueGate) matchesWork(admission reviewAdmission, state, connection string) bool {
	g := gate.generation
	return g.inputs == admission.inputs && g.state == state && g.connection == connection &&
		g.snapshot == admission.snapshot && g.inventory == admission.inventory
}
