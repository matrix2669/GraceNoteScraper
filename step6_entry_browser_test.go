package main

import (
	"context"
	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
)

// Real /lineuparr document and complete startup script, backed only by isolated
// stores/HTTP handlers. No script extraction or production service is involved.
func TestStep6EntryBrowserIntegration(t *testing.T) {
	node := os.Getenv("REVIEW_BROWSER_NODE")
	if node == "" {
		t.Skip("isolated Linux Chromium runner required")
	}
	for _, order := range []string{"config-first", "draft-first"} {
		t.Run(order, func(t *testing.T) {
			s, _ := supplementalServerFixture(t)
			var scores, reads, sideEffects atomic.Int32
			original := s.matcher
			s.matcher = func(ctx context.Context, a, b string, c []dispatcharr.MatchChannel, d []dispatcharr.Stream, e map[string]dispatcharr.Decision) (dispatcharr.CandidateSet, string, error) {
				scores.Add(1)
				return original(ctx, a, b, c, d, e)
			}
			s.impactLifecycle = "failed"
			s.startImpactCoordinator(context.Background())
			defer s.stopImpactCoordinator()
			mux := http.NewServeMux()
			mux.HandleFunc("/lineuparr", s.lineup.handlePage)
			mux.HandleFunc("/api/lineuparr/draft", func(w http.ResponseWriter, r *http.Request) {
				if order == "config-first" {
					time.Sleep(60 * time.Millisecond)
				}
				s.lineup.handleDraft(w, r)
			})
			mux.HandleFunc("/api/lineuparr/dispatcharr/config", func(w http.ResponseWriter, r *http.Request) {
				if order == "draft-first" {
					time.Sleep(60 * time.Millisecond)
				}
				s.handleConfig(w, r)
			})
			mux.HandleFunc("/api/lineuparr/dispatcharr/review", func(w http.ResponseWriter, r *http.Request) {
				reads.Add(1)
				if r.URL.Query().Get("refresh") != "" || r.URL.Query().Get("recoverValidation") != "" {
					sideEffects.Add(1)
				}
				s.handleReview(w, r)
			})
			mux.HandleFunc("/api/lineuparr/dispatcharr/supplemental-impact", s.handleSupplementalImpact)
			mux.HandleFunc("/api/lineuparr/workflow", s.lineup.handleWorkflow)
			mux.HandleFunc("/api/lineuparr/reset", s.lineup.handleBuilderReset)
			mux.HandleFunc("/api/lineuparr/tmdb-categories", func(w http.ResponseWriter, r *http.Request) {
				writeLineuparrJSON(w, 200, map[string]any{"state": "not-configured"})
			})
			mux.HandleFunc("/fixture-counts", func(w http.ResponseWriter, r *http.Request) {
				s.impactMu.Lock()
				dirty := s.impactDirty
				s.impactMu.Unlock()
				writeLineuparrJSON(w, 200, map[string]any{"reads": reads.Load(), "sideEffects": sideEffects.Load(), "scores": scores.Load(), "dirty": dirty})
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				writeLineuparrJSON(w, 200, map[string]any{"job": map[string]bool{"running": false}, "catalog": map[string]any{}, "scans": []any{}, "sources": []any{}, "postalScan": map[string]any{}, "channels": []any{}})
			})
			server := httptest.NewServer(s.observeReviewMutations(mux))
			defer server.Close()
			cmd := exec.Command(node, "tools/test_step6_entry_browser.cjs")
			cmd.Env = append(os.Environ(), "STEP6_ENTRY_URL="+server.URL)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("actual entry: %v\n%s", err, out)
			}
			t.Log(string(out))
		})
	}
}

func TestStep6LastChoiceBrowserIntegration(t *testing.T) {
	node := os.Getenv("REVIEW_BROWSER_NODE")
	if node == "" {
		t.Skip("isolated Linux Chromium runner required")
	}
	for _, scenario := range []string{"workflow", "status-read", "result-read", "result-read-unavailable", "off-page", "undo", "inventory"} {
		t.Run(scenario, func(t *testing.T) {
			var s *dispatcharrServer
			var inventory *fakeDispatcharrAPI
			if scenario == "off-page" {
				s, _ = supplementalServerFixture(t)
				inventory = s.client.(*fakeDispatcharrAPI)
			} else {
				s, inventory, _ = lastChoiceRecoveryFixture(t)
			}
			var starts, workflow, scores, finalPosts, decisions atomic.Int32
			original := s.matcher
			s.matcher = func(ctx context.Context, a, b string, c []dispatcharr.MatchChannel, d []dispatcharr.Stream, e map[string]dispatcharr.Decision) (dispatcharr.CandidateSet, string, error) {
				scores.Add(1)
				return original(ctx, a, b, c, d, e)
			}
			if scenario == "inventory" {
				s.cache.beforeImpactInstall = func() {
					conn, _ := s.config.Get()
					s.cache.observe(conn.Fingerprint(), []dispatcharr.Stream{{ID: 999, Name: "Changed stream"}})
				}
			}
			s.impactRunner = func(ctx context.Context, request dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error) {
				if scenario == "undo" {
					starts.Add(1)
					<-ctx.Done()
					return dispatcharr.ImpactResult{}, ctx.Err()
				}
				if starts.Add(1) == 1 && scenario == "workflow" {
					if status := completeTMDBDuringReview(s); status != http.StatusOK {
						t.Errorf("workflow POST: %d", status)
					}
					workflow.Add(1)
				}
				return lastChoiceMatchedAliases(request)
			}
			s.startImpactCoordinator(context.Background())
			defer s.stopImpactCoordinator()
			mux := http.NewServeMux()
			mux.HandleFunc("/lineuparr", s.lineup.handlePage)
			mux.HandleFunc("/api/lineuparr/draft", s.lineup.handleDraft)
			mux.HandleFunc("/api/lineuparr/dispatcharr/config", s.handleConfig)
			mux.HandleFunc("/api/lineuparr/dispatcharr/review", s.handleReview)
			mux.HandleFunc("/api/lineuparr/dispatcharr/decision", func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					decisions.Add(1)
				}
				s.handleDecision(w, r)
			})
			mux.HandleFunc("/api/lineuparr/dispatcharr/supplemental-impact", func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					finalPosts.Add(1)
				}
				s.handleSupplementalImpact(w, r)
			})
			mux.HandleFunc("/api/lineuparr/workflow", s.lineup.handleWorkflow)
			mux.HandleFunc("/api/lineuparr/tmdb-categories", func(w http.ResponseWriter, r *http.Request) {
				writeLineuparrJSON(w, 200, map[string]string{"state": "not-configured"})
			})
			mux.HandleFunc("/fixture-counts", func(w http.ResponseWriter, r *http.Request) {
				status := s.impactResponse()
				writeLineuparrJSON(w, 200, map[string]any{"starts": starts.Load(), "scores": scores.Load(), "fetches": inventory.streamCalls,
					"workflow": workflow.Load(), "finalPosts": finalPosts.Load(), "decisions": decisions.Load(), "serverStatus": status.State, "unresolved": status.Unresolved})
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				writeLineuparrJSON(w, 200, map[string]any{"job": map[string]bool{"running": false}, "catalog": map[string]any{}, "scans": []any{}, "sources": []any{}, "postalScan": map[string]any{}, "channels": []any{}})
			})
			server := httptest.NewServer(s.observeReviewMutations(mux))
			defer server.Close()
			cmd := exec.Command(node, "tools/test_step6_entry_browser.cjs")
			cmd.Env = append(os.Environ(), "STEP6_ENTRY_URL="+server.URL, "STEP6_ENTRY_SCENARIO="+scenario)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("actual last card: %v\n%s", err, out)
			}
			t.Log(string(out))
		})
	}
}
