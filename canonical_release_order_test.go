package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	"github.com/daniel-widrick/GraceNoteScraper/guide"
	matcher "github.com/daniel-widrick/GraceNoteScraper/lineuparr_matcher"
)

func TestCanonicalFirstKeepsCanonicalOffer(t *testing.T) {
	for _, label := range []string{"default", "saved"} {
		t.Run(label, func(t *testing.T) { testReviewReleaseIntermediate(t, label) })
	}
}
func testReviewReleaseIntermediate(t *testing.T, label string) {
	s, api := newDispatcharrTestServer(t, true)
	cfg, _, _ := s.lineup.store.Get()
	s.lineup.state.UpdateForSource(&guide.TVGuide{LineupChannels: []guide.Channel{{ID: "58690", PlacementID: "nhl", ChannelNo: "587", CallSign: "NHLHD"}}}, cfg.Fingerprint())
	api.streams = []dispatcharr.Stream{{ID: 187821, M3UAccountID: 3, Name: "NHL  |  4K -", GroupName: "US"}}
	s.lineup.automaticProjection = s.projectAutomaticExclusions
	s.lineup.derivedRevision = s.derivedRevision
	var primary, canonical, supplemental atomic.Int32
	s.matcher = func(context.Context, string, string, []dispatcharr.MatchChannel, []dispatcharr.Stream, map[string]dispatcharr.Decision) (dispatcharr.CandidateSet, string, error) {
		primary.Add(1)
		return dispatcharr.CandidateSet{}, matcher.Revision, nil
	}
	s.impactRunner = func(ctx context.Context, req dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
		s.impactMu.Lock()
		namePhase := s.canonicalDone != nil
		s.impactMu.Unlock()
		if namePhase {
			canonical.Add(1)
		} else {
			supplemental.Add(1)
		}
		return dispatcharr.CheckSupplementalImpact(ctx, req)
	}
	read := func(force bool) int {
		b, ok := s.buildReview(httptest.NewRecorder(), httptest.NewRequest("GET", "/review?limit=1", nil), force)
		if !ok {
			t.Fatal("could not read review")
		}
		return b.response.CandidateCount
	}
	if read(true) != 0 {
		t.Fatal("expected empty before canonical validation")
	}
	if label == "saved" {
		d, _ := canonicalNames(t, s)
		c := d.Channels[0]
		b, _ := json.Marshal(map[string]any{"channelId": c.ID, "sourceFingerprint": cfg.Fingerprint(), "customName": c.Name, "customNameIdentity": c.NameIdentity()})
		r := httptest.NewRequest("POST", "/api/lineuparr/channel", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.lineup.handleChannel(w, r)
		if w.Code != 200 {
			t.Fatalf("saved label: %s", w.Body.String())
		}
	}
	s.startImpactCoordinator(context.Background())
	defer s.stopImpactCoordinator()
	s.signalImpact()
	var state string
	for until := time.Now().Add(6 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		state = s.impactResponse().State
		if state == "waiting-cards" || state == "complete" || state == "failed" || state == "stale" || state == "refresh-required" {
			break
		}
	}
	cards := read(false)
	t.Logf("status=%s cards=%d canonical=%d supplemental=%d inventory=%d primary=%d unresolved=%v", state, cards, canonical.Load(), supplemental.Load(), api.streamCalls, primary.Load(), s.impactResponse().Unresolved)
	if state != "waiting-cards" || cards != 1 || canonical.Load() != 1 || supplemental.Load() != 0 {
		t.Error("canonical card/review gate regression")
	}
}
