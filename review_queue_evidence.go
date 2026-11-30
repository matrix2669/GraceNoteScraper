package main

import (
	"context"
	"net/http"
	"sync"
)

// Keep the queue/scheduler extension in its owning file, independent of peer
// server fields on peer owners. It is embedded in the stream cache.
type reviewQueueState struct {
	queueMu             sync.Mutex
	queueEvidence       *reviewQueueEvidence
	queueProjection     func()             // actual full union projection instrumentation
	beforeImpactInstall func()             // deterministic gate-to-install fixture seam
	impactGate          *impactQueueGate   // guarded by impactMu
	impactPhaseCancel   context.CancelFunc // guarded by impactMu
}

// Evidence comes only from a successful full primary/supplemental union. The
// visible prefix, admission tokens and historical counts never establish zero.
// Every save invalidates this identity; cross-save witness reuse is deliberately
// excluded because aliases can affect other cards on the same channel.
type reviewQueueGeneration struct {
	inputs                      reviewInputsRevision
	state, exportNames, derived string
	reset                       uint64
	impact                      *supplementalImpactJob
}

type reviewQueueEvidence struct {
	generation reviewQueueGeneration
	response   dispatcharrReviewResponse
}

func (s *dispatcharrServer) queueGeneration() reviewQueueGeneration {
	inputs, state, names, derived, reset := s.lineup.reviewInputsRevision(), s.lineup.builder.ReviewStateToken(), s.lineup.builder.ExportNameToken(), s.derivedRevision(), s.lineup.builder.ResetGeneration()
	// A completed comparison can introduce extra/conflict cards without a
	// durable mutation. Its immutable publication is part of the union input.
	s.impactMu.Lock()
	impact := s.queueImpactLocked()
	s.impactMu.Unlock()
	return reviewQueueGeneration{inputs, state, names, derived, reset, impact}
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
	return s.impactDirty == gate.revision && s.impactRefreshes == 0 && s.impactLifecycle != "check-needed"
}
