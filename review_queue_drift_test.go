package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type queueWaitContext struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

func (ctx *queueWaitContext) Err() error {
	ctx.once.Do(func() { close(ctx.checked) })
	return ctx.Context.Err()
}

func TestReviewQueueSupersededWaiterSkipsProjection(t *testing.T) {
	s, _ := supplementalServerFixture(t)
	var projections atomic.Int32
	s.cache.queueProjection = func() { projections.Add(1) }
	ctx := &queueWaitContext{Context: context.Background(), checked: make(chan struct{})}
	s.cache.queueMu.Lock()
	s.cache.queueEvidence = nil
	done := make(chan bool, 1)
	go func() { done <- s.finalCheckQueueClear(ctx, 0) }()
	<-ctx.checked
	s.deferImpactAfterUndo()
	s.cache.queueMu.Unlock()
	if <-done || projections.Load() != 0 || s.impactResponse().State != "check-needed" {
		t.Fatalf("superseded waiter touched the queue or Undo status: projections=%d state=%s", projections.Load(), s.impactResponse().State)
	}
}

func completeTMDBDuringReview(s *dispatcharrServer) int {
	cfg, _, _ := s.lineup.store.Get()
	body, _ := json.Marshal(map[string]string{"action": "complete-tmdb", "sourceFingerprint": cfg.Fingerprint()})
	request := httptest.NewRequest(http.MethodPost, "/api/lineuparr/workflow", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	s.observeReviewMutations(http.HandlerFunc(s.lineup.handleWorkflow)).ServeHTTP(response, request)
	return response.Code
}

func TestReviewQueueProjectionDriftSettlesAndAllowsFinalCheck(t *testing.T) {
	s, _ := supplementalServerFixture(t)
	var once sync.Once
	posted := make(chan int, 1)
	var projections atomic.Int32
	s.cache.queueProjection = func() {
		projections.Add(1)
		once.Do(func() { posted <- completeTMDBDuringReview(s) })
	}
	s.startImpactCoordinator(context.Background())
	defer s.stopImpactCoordinator()
	s.signalImpact()
	select {
	case status := <-posted:
		if status != http.StatusOK {
			t.Fatalf("workflow POST %d", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not project the queue")
	}
	awaitImpact(t, s, "stale")
	s.impactMu.Lock()
	signals, job := len(s.impactSignal), s.impact
	s.impactMu.Unlock()
	if signals != 0 || job != nil || projections.Load() != 1 {
		t.Fatalf("drift was not settled without scheduling: signals=%d job=%v projections=%d", signals, job != nil, projections.Load())
	}
	w := supplementalRequest(t, s, http.MethodPost, "/supplemental-impact", map[string]any{})
	if w.Code != http.StatusAccepted {
		t.Fatalf("Final check: %d %s", w.Code, w.Body.String())
	}
	awaitImpact(t, s, "waiting-cards")
	if projections.Load() != 2 {
		t.Fatalf("expected one new complete projection, got %d", projections.Load())
	}
	t.Logf("workflow POST 200, abandoned projection settled stale, Final check reached waiting-cards; projections=%d", projections.Load())
}
