package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	"github.com/daniel-widrick/GraceNoteScraper/guide"
	matcher "github.com/daniel-widrick/GraceNoteScraper/lineuparr_matcher"
)

// The review owner provides the full queue and these fault injection seams.
// These tests execute only when both owners are present.
type canonicalQueueFixture interface {
	finalCheckQueueClear(context.Context, uint64) bool
	withImpactGate(context.Context, uint64) context.Context
	setCanonicalQueueFixtureHooks(beforePublish, beforeSupplemental, project func())
}

type canonicalQueueCounters struct {
	canonical    atomic.Int32
	supplemental atomic.Int32
	primary      atomic.Int32
	projected    atomic.Int32
}

func canonicalEmptyQueueFixture(t *testing.T) (*dispatcharrServer, canonicalQueueFixture, *canonicalQueueCounters, *fakeDispatcharrAPI) {
	t.Helper()
	s, api := newDispatcharrTestServer(t, true)
	queue, ok := any(s).(canonicalQueueFixture)
	if !ok {
		t.Skip("requires the unified stream review owner")
	}
	cfg, _, _ := s.lineup.store.Get()
	s.lineup.state.UpdateForSource(&guide.TVGuide{LineupChannels: []guide.Channel{
		{ID: "58690", PlacementID: "nhl", ChannelNo: "587", CallSign: "NHLHD"},
	}}, cfg.Fingerprint())
	api.streams = []dispatcharr.Stream{{ID: 187821, M3UAccountID: 3, Name: "NHL  |  4K -", GroupName: "US"}}
	s.lineup.automaticProjection = s.projectAutomaticExclusions
	s.lineup.derivedRevision = s.derivedRevision
	count := new(canonicalQueueCounters)
	s.matcher = func(context.Context, string, string, []dispatcharr.MatchChannel, []dispatcharr.Stream, map[string]dispatcharr.Decision) (dispatcharr.CandidateSet, string, error) {
		count.primary.Add(1)
		return dispatcharr.CandidateSet{}, matcher.Revision, nil
	}
	s.impactRunner = func(ctx context.Context, request dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
		s.impactMu.Lock()
		canonical := s.canonicalDone != nil
		s.impactMu.Unlock()
		if canonical {
			count.canonical.Add(1)
		} else {
			count.supplemental.Add(1)
		}
		return dispatcharr.CheckSupplementalImpact(ctx, request)
	}
	queue.setCanonicalQueueFixtureHooks(nil, nil, func() { count.projected.Add(1) })
	w := httptest.NewRecorder()
	build, ok := s.buildReview(w, httptest.NewRequest(http.MethodGet, "/review", nil), true)
	if !ok || build.response.CandidateCount != 0 {
		t.Fatalf("expected a captured empty queue, got %d, %v: %s", build.response.CandidateCount, ok, w.Body.String())
	}
	return s, queue, count, api
}

func canonicalQueueRevision(s *dispatcharrServer) uint64 {
	s.impactMu.Lock()
	defer s.impactMu.Unlock()
	return s.impactDirty
}

func TestCanonicalQueueGenerationSupersession(t *testing.T) {
	ctx := context.Background()
	for _, point := range []string{"entry", "publication", "unchanged-snapshot-publication"} {
		t.Run(point, func(t *testing.T) {
			s, queue, count, api := canonicalEmptyQueueFixture(t)
			revision := canonicalQueueRevision(s)
			if !queue.finalCheckQueueClear(ctx, revision) {
				t.Fatal("expected empty queue at first gate")
			}
			before := snapshotIdentity(s.snapshot)
			var supersessions int
			supersede := func() {
				supersessions++
				if point == "unchanged-snapshot-publication" {
					s.reviewMu.Lock()
					s.canonical = &canonicalValidation{generation: "new-proof"}
					s.reviewMu.Unlock()
					return
				}
				// Change scheduler generation alone. A check based on the
				// newly captured input tokens or context alone would pass.
				s.impactMu.Lock()
				s.impactDirty++
				s.impactMu.Unlock()
			}
			var wantStarts int32
			if point == "entry" {
				supersede()
			} else {
				wantStarts = 1
				queue.setCanonicalQueueFixtureHooks(supersede, nil, func() { count.projected.Add(1) })
			}
			if outcome := s.runCanonicalQueuePhase(ctx, revision); outcome != canonicalPhaseSuperseded {
				t.Fatalf("got canonical outcome %s", outcome)
			}
			t.Logf("inventory=%d primary=%d full-union=%d canonical=%d supplemental=%d", api.streamCalls, count.primary.Load(), count.projected.Load(), count.canonical.Load(), count.supplemental.Load())
			if supersessions != 1 || count.canonical.Load() != wantStarts || count.supplemental.Load() != 0 || snapshotIdentity(s.snapshot) != before {
				t.Fatal("superseded work crossed the generation fence")
			}
			if point == "unchanged-snapshot-publication" {
				if s.canonical == nil || s.canonical.generation != "new-proof" {
					t.Fatal("obsolete worker replaced the newer canonical proof")
				}
			} else if s.canonical != nil {
				t.Fatal("superseded canonical proof published")
			}
		})
	}
}

func TestCanonicalQueueNewLeadsBlockSupplemental(t *testing.T) {
	s, _, count, api := canonicalEmptyQueueFixture(t)
	ctx := context.Background()
	s.startImpactCoordinator(ctx)
	defer s.stopImpactCoordinator()
	s.signalImpact()
	awaitImpact(t, s, "waiting-cards")
	w := httptest.NewRecorder()
	build, ok := s.buildReview(w, httptest.NewRequest(http.MethodGet, "/review?limit=1", nil), false)
	t.Logf("inventory=%d primary=%d full-union=%d canonical=%d supplemental=%d cards=%d", api.streamCalls, count.primary.Load(), count.projected.Load(), count.canonical.Load(), count.supplemental.Load(), build.response.CandidateCount)
	if !ok || build.response.CandidateCount == 0 || count.canonical.Load() != 1 || count.supplemental.Load() != 0 || count.primary.Load() != 1 || api.streamCalls != 1 {
		t.Fatalf("the second gate did not reopen canonical cards: %s", w.Body.String())
	}
}

func TestCanonicalQueueUnchangedSnapshotBlocksSupplementalInstallation(t *testing.T) {
	ctx := context.Background()
	s, queue, count, api := canonicalEmptyQueueFixture(t)
	revision := canonicalQueueRevision(s)
	if !queue.finalCheckQueueClear(ctx, revision) {
		t.Fatal("expected empty queue before canonical comparison")
	}
	before := snapshotIdentity(s.snapshot)
	s.runCanonicalQueuePhase(ctx, revision)
	s.reviewMu.Lock()
	proof := s.canonical
	if proof == nil || len(proof.leads) == 0 || snapshotIdentity(s.snapshot) != before {
		s.reviewMu.Unlock()
		t.Fatal("fixture requires a proof that adds leads without rescoring")
	}
	s.canonical = nil
	s.reviewMu.Unlock()
	if !queue.finalCheckQueueClear(ctx, revision) {
		t.Fatal("expected empty queue before concurrent proof publication")
	}
	var publications int
	queue.setCanonicalQueueFixtureHooks(nil, func() {
		s.reviewMu.Lock()
		s.canonical = proof
		s.reviewMu.Unlock()
		publications++
	}, func() { count.projected.Add(1) })
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/background-validation", nil).WithContext(queue.withImpactGate(ctx, revision))
	s.startSupplementalImpact(w, r, true)
	if publications != 1 || w.Code != http.StatusConflict || count.supplemental.Load() != 0 || s.impact != nil {
		t.Fatalf("unchanged-snapshot proof passed the installation gate: %d %s", w.Code, w.Body.String())
	}
	if queue.finalCheckQueueClear(ctx, revision) || s.impactResponse().State != "waiting-cards" {
		t.Fatal("new proof inherited empty-queue evidence")
	}
	t.Logf("inventory=%d primary=%d full-union=%d canonical=%d supplemental=%d", api.streamCalls, count.primary.Load(), count.projected.Load(), count.canonical.Load(), count.supplemental.Load())
}
