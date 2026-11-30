package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/daniel-widrick/GraceNoteScraper/appconfig"
	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

func TestRemoveMissingWarningKeepsPresentGroupSiblings(t *testing.T) {
	for _, returned := range []bool{false, true} {
		t.Run(map[bool]string{false: "exact missing only", true: "returned before removal"}[returned], func(t *testing.T) {
			s, v := supplementalServerFixture(t)
			cfg, _, _ := s.lineup.store.Get()
			conn, _ := s.config.Get()
			g := v.Supplemental.Candidates[0]
			n := g.StreamNames[0]
			missing := g.Constituents[0]

			missing.GroupKey = "supp:shared"
			missing.OperationID = "same-operation"
			missing.Decision = "confirmed"
			missing.StreamName = "Missing Fixture HD"
			missing.StreamID = 912
			missing.StreamFingerprint = "missing-fixture"
			missing.Key = builder.SupplementalKey(missing)
			present := g.Constituents[0]

			present.GroupKey = missing.GroupKey
			present.OperationID = missing.OperationID
			present.Decision = "confirmed"
			present.Key = builder.SupplementalKey(present)
			if err := s.lineup.builder.SaveSupplementalDecisions(cfg.Fingerprint(), s.lineup.builder.ReviewInputToken(), []builder.SupplementalDecision{missing, present}, false, func(f func() error) error { return f() }); err != nil {
				t.Fatal(err)
			}
			primary := []builder.MatchDecision{
				{Key: "missing-primary", ChannelID: g.ChannelID, StreamName: missing.StreamName, NormalizedAlias: "same", Decision: "confirmed", DispatcharrFingerprint: conn.Fingerprint(), StreamKey: "old-missing", StreamFingerprint: "old-missing"},
				{Key: "present-primary", ChannelID: g.ChannelID, StreamName: n, NormalizedAlias: "same", Decision: "confirmed", DispatcharrFingerprint: conn.Fingerprint(), StreamKey: "original-present", StreamFingerprint: "original-present"},
				{Key: "other-connection", ChannelID: g.ChannelID, StreamName: missing.StreamName, Decision: "confirmed", DispatcharrFingerprint: "other", StreamKey: "different", StreamFingerprint: "different"},
			}
			if err := s.lineup.builder.SetMatchDecisions(cfg.Fingerprint(), primary); err != nil {
				t.Fatal(err)
			}
			get := func() dispatcharrReviewResponse {
				w := httptest.NewRecorder()
				s.handleReview(w, httptest.NewRequest("GET", "/review", nil))
				var r dispatcharrReviewResponse
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
					t.Fatal(w.Code, w.Body.String())
				}
				return r
			}
			items := get().Coverage.MissingConfirmations
			if len(items) != 1 || items[0].Name != missing.StreamName {
				t.Fatalf("warnings: %+v", items)
			}
			before := s.lineup.builder.ReviewStateToken()
			if returned {
				f := s.client.(*fakeDispatcharrAPI)
				f.streams = append(f.streams, dispatcharr.Stream{ID: 876, M3UAccountID: 7, Name: " MISSING  FIXTURE HD "})
				w := httptest.NewRecorder()
				s.handleReview(w, httptest.NewRequest("GET", "/review?refresh=true", nil))
				if w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
				if items := get().Coverage.MissingConfirmations; len(items) != 0 {
					t.Fatalf("replacement is not missing: %+v", items)
				}
				before = s.lineup.builder.ReviewStateToken()
			}
			projection := s.lineup.automaticProjection
			s.lineup.automaticProjection = func(*builder.Draft, appconfig.Config) {
				t.Error("Remove must not project automatic matching to verify an exact missing choice")
			}
			w := supplementalRequest(t, s, http.MethodDelete, "/decision", map[string]any{"missing": items[0]})
			s.lineup.automaticProjection = projection
			if returned {
				if w.Code != 409 || s.lineup.builder.ReviewStateToken() != before {
					t.Fatal(w.Code, w.Body.String())
				}
				return
			}
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			saved := s.lineup.builder.SupplementalDecisions(cfg.Fingerprint())
			matches := s.lineup.builder.MatchDecisions(cfg.Fingerprint())
			if len(saved) != 1 || saved[present.Key].Key == "" || len(matches) != 2 || matches["present-primary"].Key == "" || matches["other-connection"].Key == "" {
				t.Fatal("removed a nonmissing or unrelated saved choice")
			}
			if len(get().Coverage.MissingConfirmations) != 0 || s.impactResponse().State != "check-needed" {
				t.Fatal("warning remained or removal scheduled a check")
			}
		})
	}
}
