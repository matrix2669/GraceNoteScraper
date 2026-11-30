package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daniel-widrick/GraceNoteScraper/appconfig"
	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	"github.com/daniel-widrick/GraceNoteScraper/guide"
	lineuparrbuilder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
	lineuparrmatcher "github.com/daniel-widrick/GraceNoteScraper/lineuparr_matcher"
)

const (
	dispatcharrStreamCacheAge = 5 * time.Minute
	dispatcharrReviewLimit    = 100
	dispatcharrReviewMaxLimit = 5000
)

type dispatcharrAPI interface {
	Test(context.Context, dispatcharr.Config) error
	Streams(context.Context, dispatcharr.Config) ([]dispatcharr.Stream, error)
	Reset()
}

type dispatcharrServer struct {
	canonical                            *canonicalValidation // guarded by reviewMu
	canonicalCancel                      context.CancelFunc   // guarded by impactMu
	canonicalDone                        chan struct{}        // guarded by impactMu
	lifecycleStageCheck                  func(string) error   // isolated projection/fence fault injection; nil in production
	lifecycleMu                          sync.Mutex
	lifecycleSource, lifecycleConnection string
	lifecycleResult                      lineuparrbuilder.LifecycleResult
	lifecycleUnsafe                      bool
	lifecycleProcessEpoch                string
	impactMu                             sync.Mutex
	impactLaunchMu                       sync.Mutex
	impactCompleted                      *supplementalImpactJob
	impactSignal                         chan struct{}
	impactContext                        context.Context
	impactStop                           context.CancelFunc
	impactStopped                        chan struct{}
	impactDirty                          uint64
	impactRequestedKey                   string
	impactRefreshes                      int
	impactLifecycle                      string
	impact                               *supplementalImpactJob
	impactCache                          dispatcharr.ImpactCache
	impactRunner                         func(context.Context, dispatcharr.ImpactRequest) (dispatcharr.ImpactResult, error)
	supplementalMu                       sync.Mutex
	supplementalPreparation              supplementalPreparation
	supplementalAdmission                supplementalAdmission
	lineup                               *lineuparrServer
	config                               *dispatcharr.ConfigStore
	client                               dispatcharrAPI
	configMu                             sync.Mutex
	cache                                dispatcharrStreamCache
	reviewMu                             sync.RWMutex
	automaticMu                          sync.Mutex
	automaticCache                       cachedAutomaticView
	admission                            reviewAdmission
	operationScope                       string
	operations                           map[string]reviewOperation
	review                               dispatcharrCandidateCache
	refreshMu                            sync.Mutex
	progressMu                           sync.Mutex
	progress                             dispatcharrMatchProgress
	snapshot                             dispatcharrMatchSnapshot
	matcher                              func(context.Context, string, string, []dispatcharr.MatchChannel, []dispatcharr.Stream, map[string]dispatcharr.Decision) (dispatcharr.CandidateSet, string, error)
}

type dispatcharrMatchProgress struct {
	Stage     string `json:"stage"`
	Completed int    `json:"completed"`
	Total     int    `json:"total"`
}

func (s *dispatcharrServer) setMatchProgress(stage string, completed, total int) {
	s.progressMu.Lock()
	s.progress = dispatcharrMatchProgress{stage, completed, total}
	s.progressMu.Unlock()
}

func (s *dispatcharrServer) handleProgress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.progressMu.Lock()
	progress := s.progress
	s.progressMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeLineuparrJSON(w, http.StatusOK, progress)
}

type dispatcharrMatchSnapshot struct {
	reviewInputs           []lineuparrbuilder.InputChannel
	reviewSources          *lineuparrbuilder.SourceCapture
	supplementalInputs     reviewInputsRevision
	supplementalBound      bool
	guide                  *guide.TVGuide
	channels               []dispatcharr.MatchChannel
	dispatcharrFingerprint string
	lineupFingerprint      string
	digest                 string
	candidates             []dispatcharr.Candidate
	identityStreams        []dispatcharr.IdentityStream
	safeStreams            []dispatcharr.Stream
	streamCount            int
	inventoryDigest        string
	fetchedAt              time.Time
	version                string
	warning                string
}

type dispatcharrCandidateCache struct {
	dispatcharrFingerprint string
	lineupFingerprint      string
	candidates             map[string]dispatcharr.Candidate
	groups                 map[string][]string
}

type dispatcharrStreamCache struct {
	mu          sync.Mutex
	fingerprint string
	fetchedAt   time.Time
	streams     []dispatcharr.Stream
	digest      string

	reviewQueueState
}

type dispatcharrConfigResponse struct {
	Configured bool   `json:"configured"`
	BaseURL    string `json:"baseUrl,omitempty"`
	AuthMethod string `json:"authMethod,omitempty"`
	Username   string `json:"username,omitempty"`
}

type dispatcharrReviewDecision struct {
	reviewIdentity
	ChannelDisplayName string    `json:"channelDisplayName,omitempty"`
	ChannelCallSign    string    `json:"channelCallSign,omitempty"`
	NeedsReview        bool      `json:"needsReview,omitempty"`
	ReviewWarning      string    `json:"reviewWarning,omitempty"`
	Key                string    `json:"key"`
	Decision           string    `json:"decision"`
	ChannelID          string    `json:"channelId"`
	ChannelNumber      string    `json:"channelNumber"`
	ChannelName        string    `json:"channelName"`
	StreamID           int64     `json:"streamId"`
	StreamName         string    `json:"streamName"`
	TVGID              string    `json:"tvgId,omitempty"`
	M3UAccountID       int64     `json:"m3uAccountId"`
	M3UAccountIDs      []int64   `json:"m3uAccountIds,omitempty"`
	StreamCount        int       `json:"streamCount"`
	StreamNames        []string  `json:"streamNames,omitempty"`
	TVGIDs             []string  `json:"tvgIds,omitempty"`
	Score              int       `json:"score"`
	Reason             string    `json:"reason"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

type dispatcharrReviewResponse struct {
	Lifecycle            lineuparrbuilder.LifecycleResult `json:"lifecycle"`
	ReviewItems          []any                            `json:"reviewItems"`
	ReviewedItems        []any                            `json:"reviewedItems"`
	SupplementalImpact   supplementalImpactResponse       `json:"supplementalImpact"`
	Supplemental         supplementalReview               `json:"supplemental"`
	OperationScope       string                           `json:"operationScope"`
	DecisionTokens       map[string]string                `json:"decisionTokens"`
	Coverage             dispatcharrCoverage              `json:"coverage"`
	Automatic            automaticMatchView               `json:"automatic"`
	ReviewStatus         string                           `json:"reviewStatus"`
	StreamCount          int                              `json:"streamCount"`
	CandidateCount       int                              `json:"candidateCount"`
	CandidateStreamCount int                              `json:"candidateStreamCount"`
	ConfirmedCount       int                              `json:"confirmedCount"`
	DeniedCount          int                              `json:"deniedCount"`
	FetchedAt            time.Time                        `json:"fetchedAt"`
	Cached               bool                             `json:"cached"`
	Warning              string                           `json:"warning,omitempty"`
	VisibleLimit         int                              `json:"visibleLimit"`
	Candidates           []dispatcharr.CandidateGroup     `json:"candidates"`
	Decisions            []dispatcharrReviewDecision      `json:"decisions"`
}

type dispatcharrReviewBuild struct {
	response       dispatcharrReviewResponse
	candidates     []dispatcharr.Candidate
	dispatchConfig dispatcharr.Config
	lineupConfig   appconfig.Config
}

func (s *dispatcharrServer) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		config, configured := s.config.Get()
		writeLineuparrJSON(w, http.StatusOK, dispatcharrConfigResponse{
			Configured: configured,
			BaseURL:    config.BaseURL,
			AuthMethod: config.AuthMethod,
			Username:   config.Username,
		})
	case http.MethodPost:
		// Connection tests/reset and stream refresh share client authentication
		// state. Serialize them so an in-flight old-credential refresh cannot
		// republish a snapshot after Save and Test has cleared it.
		if !s.refreshMu.TryLock() {
			http.Error(w, "A stream refresh or connection test is already running", http.StatusConflict)
			return
		}
		defer s.refreshMu.Unlock()
		if !requireJSONContentType(w, r) {
			return
		}
		var body struct {
			BaseURL    string `json:"baseUrl"`
			AuthMethod string `json:"authMethod"`
			Username   string `json:"username"`
			Password   string `json:"password"`
			APIKey     string `json:"apiKey"`
		}
		if !decodeLineuparrRequest(w, r, &body) {
			return
		}
		s.configMu.Lock()
		defer s.configMu.Unlock()
		existing, configured := s.config.Get()
		method := strings.ToLower(strings.TrimSpace(body.AuthMethod))
		if method == "" {
			method = dispatcharr.AuthPassword
		}
		sameConnection := configured && strings.TrimRight(strings.TrimSpace(body.BaseURL), "/") == existing.BaseURL && method == existing.AuthMethod
		if method == dispatcharr.AuthPassword && strings.TrimSpace(body.Password) == "" && sameConnection && strings.TrimSpace(body.Username) == existing.Username {
			body.Password = existing.Password
		}
		if method == dispatcharr.AuthAPIKey && strings.TrimSpace(body.APIKey) == "" && sameConnection {
			body.APIKey = existing.APIKey
		}
		config, err := (dispatcharr.Config{
			BaseURL: body.BaseURL, AuthMethod: method, Username: body.Username, Password: body.Password, APIKey: body.APIKey,
		}).Normalized()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		testContext, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := s.client.Test(testContext, config); err != nil {
			http.Error(w, "Unable to connect: "+err.Error(), http.StatusBadGateway)
			return
		}
		if err := s.config.Save(config); err != nil {
			http.Error(w, "Unable to save Dispatcharr connection: "+err.Error(), http.StatusInternalServerError)
			return
		}
		s.client.Reset()
		s.cache.clear()
		s.clearCandidateCache()
		writeLineuparrJSON(w, http.StatusOK, dispatcharrConfigResponse{
			Configured: true, BaseURL: config.BaseURL, AuthMethod: config.AuthMethod, Username: config.Username,
		})
	case http.MethodDelete:
		if !s.refreshMu.TryLock() {
			http.Error(w, "A stream refresh or connection test is already running", http.StatusConflict)
			return
		}
		defer s.refreshMu.Unlock()
		s.configMu.Lock()
		defer s.configMu.Unlock()
		if err := s.config.Clear(); err != nil {
			http.Error(w, "Unable to remove Dispatcharr connection: "+err.Error(), http.StatusInternalServerError)
			return
		}
		s.client.Reset()
		s.cache.clear()
		s.clearCandidateCache()
		writeLineuparrJSON(w, http.StatusOK, dispatcharrConfigResponse{Configured: false})
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *dispatcharrServer) handleReview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	build, ok := s.buildReview(w, r, strings.EqualFold(r.URL.Query().Get("refresh"), "true"))
	if !ok {
		return
	}
	if strings.EqualFold(r.URL.Query().Get("refresh"), "true") {
		s.signalImpact()
	}
	// Cached browsing is observational. Explicit Final check uses its POST endpoint.
	build.response.SupplementalImpact = s.impactResponse()
	writeLineuparrJSON(w, http.StatusOK, build.response)
}

func (s *dispatcharrServer) handleDecision(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.handleDecisionReceipt(w, r)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	var body struct {
		Key       string                     `json:"key"`
		Operation string                     `json:"operation"`
		Decision  string                     `json:"decision,omitempty"`
		TVGIDs    []string                   `json:"tvgIds"`
		Missing   *missingReviewConfirmation `json:"missing,omitempty"`
	}
	if !decodeLineuparrRequest(w, r, &body) {
		return
	}
	body.Key = strings.TrimSpace(body.Key)
	if body.Key == "" && body.Missing == nil {
		http.Error(w, "match decision key is required", http.StatusBadRequest)
		return
	}

	// A refresh/connection operation cannot replace admission between validation
	// and the durable write. Keep this lock independent of derived read work.
	if !s.refreshMu.TryLock() {
		http.Error(w, "Stream refresh or connection change in progress; retry this choice", 409)
		return
	}
	defer s.refreshMu.Unlock()
	if body.Missing != nil {
		if r.Method != http.MethodDelete || body.Key != "" {
			http.Error(w, "A warning removal must use DELETE and cannot undo a group", 400)
			return
		}
		s.removeMissingReviewChoice(w, r, *body.Missing)
		return
	}
	if strings.HasPrefix(body.Key, "supp:") {
		s.handleSupplementalDecision(w, r, body.Key, body.Operation, strings.ToLower(strings.TrimSpace(body.Decision)))
		return
	}

	if r.Method == http.MethodDelete {
		dispatchConfig, configured := s.config.Get()
		if !configured {
			http.Error(w, "Connect Dispatcharr before reviewing matches", http.StatusConflict)
			return
		}
		lineupConfig, configured, _ := s.lineup.store.Get()
		if !configured {
			http.Error(w, "Choose a provider first", 409)
			return
		}
		stored := s.lineup.builder.MatchDecisions(lineupConfig.Fingerprint())
		existing := stored[body.Key]
		if existing.Key == "" {
			http.Error(w, "match decision does not belong to the active sources", http.StatusNotFound)
			return
		}
		alias := dispatcharr.ReviewIdentity(existing.StreamName, existing.NormalizedAlias)
		keys := make([]string, 0)
		for key, decision := range stored {
			if decision.Decision == existing.Decision && decision.ChannelID == existing.ChannelID && decision.ReviewKind == existing.ReviewKind && dispatcharr.ReviewIdentity(decision.StreamName, decision.NormalizedAlias) == alias {
				keys = append(keys, key)
			}
		}
		if !s.saveWhileCurrent(dispatchConfig, lineupConfig, func() error {
			return s.lineup.builder.ClearMatchDecisions(lineupConfig.Fingerprint(), keys)
		}, w) {
			return
		}
		s.retireDecisionOperations(keys)
		s.deferImpactAfterUndo()
		writeLineuparrJSON(w, http.StatusOK, map[string]bool{"saved": true})
		return
	}

	body.Decision = strings.ToLower(strings.TrimSpace(body.Decision))
	if body.Decision != "confirmed" && body.Decision != "denied" {
		http.Error(w, "decision must be confirmed or denied", http.StatusBadRequest)
		return
	}
	dispatchConfig, configured := s.config.Get()
	if !configured {
		http.Error(w, "Connect Dispatcharr before reviewing matches", http.StatusConflict)
		return
	}
	lineupConfig, configured, _ := s.lineup.store.Get()
	if !configured {
		http.Error(w, "Choose a provider first", 409)
		return
	}
	if body.Operation == "" {
		http.Error(w, "This review client is out of date; reload the page before choosing again", 409)
		return
	}
	candidates, admission, found := s.admittedCandidates(body.Key)
	if !found || admission.operation != body.Operation {
		http.Error(w, "match candidate is no longer current; reload match review", 409)
		return
	}
	if !s.lineup.reusableEvidence() {
		if _, built := s.buildReview(w, r, false); !built {
			return
		}
		candidates, admission, found = s.admittedCandidates(body.Key)
	}
	if !found || admission.operation != body.Operation {
		http.Error(w, "match candidate is no longer current; reload match review", 409)
		return
	}
	selectedTVGIDs := make(map[string]bool)
	for _, value := range body.TVGIDs {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
			selectedTVGIDs[value] = true
		}
	}
	decisions := make([]lineuparrbuilder.MatchDecision, 0, len(candidates))
	for index, candidate := range candidates {
		tvgID := candidate.TVGID
		if body.TVGIDs != nil && !selectedTVGIDs[strings.ToLower(strings.TrimSpace(tvgID))] {
			tvgID = ""
		}
		decisionKey := candidate.Key
		if index == 0 {
			decisionKey = body.Key
		}
		decisions = append(decisions, lineuparrbuilder.MatchDecision{
			ReviewKind: candidate.ReviewKind, MatcherVersion: candidate.MatcherVersion,
			Key: decisionKey, Decision: body.Decision,
			DispatcharrFingerprint: candidate.Source, StreamFingerprint: candidate.StreamHash,
			StreamKey: candidate.StreamKey, StreamID: candidate.StreamID, M3UAccountID: candidate.M3UAccountID,
			ChannelID: candidate.ChannelID, ChannelNumber: candidate.ChannelNumber, ChannelName: candidate.ChannelName,
			StreamName: candidate.StreamName, NormalizedAlias: candidate.NormalizedAlias,
			TVGID: tvgID, Score: candidate.Score, NameScore: candidate.NameScore, Reason: candidate.Reason,
		})
	}
	committedInputs := ""
	if !s.saveWhileCurrent(dispatchConfig, lineupConfig, func() error {
		return s.commitAdmittedDecision(admission, func() error {
			var err error
			committedInputs, err = s.lineup.builder.SaveAdmittedMatchDecisions(lineupConfig.Fingerprint(), admission.inputs.choices, decisions, admission.retryOnly, func(write func() error) error {
				return s.whileAdmissionSnapshot(admission, func() error {
					if err := r.Context().Err(); err != nil {
						return err
					}
					return write()
				})
			})
			return err
		})
	}, w) {
		return
	}
	members := make([]string, len(decisions))
	for i, d := range decisions {
		members[i] = d.Key
	}
	s.recordDecisionReceipt(body.Key, body.Decision, committedInputs, admission, candidates, members)
	if !admission.retryOnly {
		s.signalDecisionImpact()
	}

	writeLineuparrJSON(w, http.StatusOK, map[string]bool{"saved": true})
}

func (s *dispatcharrServer) buildReview(w http.ResponseWriter, r *http.Request, force bool) (dispatcharrReviewBuild, bool) {
	if force {
		return s.buildReviewMode(w, r, true, false)
	}
	generation := s.queueGeneration()
	build, ok := s.buildReviewMode(w, r, false, false)
	if ok && generation == s.queueGeneration() {
		s.rememberQueueEvidence(generation, build.response)
	}
	return build, ok
}

// A final-check eligibility read uses the same full queue but never fetches
// streams, obtains provider data, or replaces decision admissions.
func (s *dispatcharrServer) buildReviewMode(w http.ResponseWriter, r *http.Request, force, queueOnly bool) (dispatcharrReviewBuild, bool) {
	var queueSnapshot string
	if queueOnly {
		inputs := s.lineup.reviewInputsRevision()
		state := s.lineup.builder.ReviewStateToken()
		s.reviewMu.RLock()
		captured := s.snapshot
		s.reviewMu.RUnlock()
		queueSnapshot = snapshotIdentity(captured)
		dispatch, configured := s.config.Get()
		if !configured || !s.automaticImpactSnapshotCurrent(captured, inputs, inputs.config, dispatch) || captured.reviewSources == nil || captured.reviewInputs == nil {
			http.Error(w, "Refresh streams to check the current review queue", http.StatusConflict)
			return dispatcharrReviewBuild{}, false
		}
		read := capturedReviewDraft(func(w http.ResponseWriter, r *http.Request) (*lineuparrbuilder.Draft, appconfig.Config, []lineuparrbuilder.InputChannel, bool) {
			draft, ok := s.buildCapturedImpactDraft(w, r, captured, inputs.config, inputs, state)
			return draft, inputs.config, nil, ok
		})
		r = r.WithContext(context.WithValue(r.Context(), capturedReviewDraftKey{}, read))
	}

	// Acquire before reading configuration: credentials deliberately do not form
	// part of the durable connection fingerprint. A save must not slip between
	// capturing credentials and reserving the refresh operation.
	if force {
		if !s.refreshMu.TryLock() {
			http.Error(w, "A stream refresh or connection test is already running", http.StatusConflict)
			return dispatcharrReviewBuild{}, false
		}
		defer s.refreshMu.Unlock()
		s.beginImpactRefresh()
		defer s.endImpactRefresh()
		s.setMatchProgress("fetching", 0, 0)
		defer s.setMatchProgress("idle", 0, 0)
	}
	visibleLimit, err := dispatcharrVisibleLimit(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return dispatcharrReviewBuild{}, false
	}
	dispatchConfig, configured := s.config.Get()
	if !configured {
		http.Error(w, "Connect Dispatcharr to review M3U matches", http.StatusConflict)
		return dispatcharrReviewBuild{}, false
	}
	reviewState := s.lineup.builder.ReviewStateToken()
	var lifecyclePlan *lineuparrbuilder.LifecycleProjection
	lifecycleCommitted := false
	defer func() {
		if lifecyclePlan != nil && !lifecycleCommitted {
			s.lifecycleMu.Lock()
			s.lifecycleUnsafe = true
			s.lifecycleMu.Unlock()
		}
	}()
	var reader lineuparrbuilder.ReviewProjection = s.lineup.builder
	lifecycle := lineuparrbuilder.LifecycleResult{Status: "not-checked", Reason: "Lifecycle is checked only during a successful explicit refresh"}
	admissionInputs := s.lineup.reviewInputsRevision()
	currentGuide := s.lineup.state.Get()
	if !force {
		lifecycle = s.previousLifecycle(admissionInputs.config.Fingerprint(), dispatchConfig.Fingerprint())
	}
	draft, lineupConfig, _, ok := s.lineup.buildDraft(w, r)
	if !ok {
		if force {
			s.invalidateRefreshLifecycle(dispatchConfig, admissionInputs.config, admissionInputs, reviewState)
		}
		return dispatcharrReviewBuild{}, false
	}

	channels, includedTargets := dispatcharrSnapshotChannels(draft)
	digest := dispatcharrInputDigest(channels)
	s.reviewMu.RLock()
	snapshot := s.snapshot
	expectedSnapshot := snapshotIdentity(snapshot)
	s.reviewMu.RUnlock()
	snapshot = s.canonicalReviewSnapshot(channels, snapshot, admissionInputs)
	// Removing targets can reuse the previous scan. Remember the reduced input
	// set so a later addition is not silently treated as part of that review.
	if !queueOnly && snapshot.dispatcharrFingerprint == dispatchConfig.Fingerprint() && snapshot.lineupFingerprint == lineupConfig.Fingerprint() && !snapshot.fetchedAt.IsZero() && dispatcharrInputsSubset(channels, snapshot.channels) {
		previousDigest := snapshot.digest
		snapshot.channels = channels
		snapshot.digest = digest
		s.reviewMu.Lock()
		if s.snapshot.digest == previousDigest && s.snapshot.fetchedAt.Equal(snapshot.fetchedAt) {
			s.snapshot = snapshot
			expectedSnapshot = snapshotIdentity(snapshot)
		}
		s.reviewMu.Unlock()
	}

	if force {
		streams, fetchErr := s.client.Streams(r.Context(), dispatchConfig)
		failureMessage := "Unable to fetch Dispatcharr streams. Check the connection and retry Refresh streams."
		var matches dispatcharr.CandidateSet
		var version string
		var identityStreams []dispatcharr.IdentityStream
		var inventoryDigest string
		if fetchErr == nil {
			identityStreams = dispatcharr.ProjectIdentityInventory(streams)
			inventoryDigest = streamInventoryDigest(streams)
			s.cache.observe(dispatchConfig.Fingerprint(), streams)
			matcher := s.matcher
			if matcher == nil {
				matcher = dispatcharr.MatchStreamCandidatesWithLineuparr
			}
			country := lineupConfig.Gracenote.Country
			if country == "USA" {
				country = "US"
			}
			if country == "CAN" {
				country = "CA"
			}
			s.setMatchProgress("matching", 0, len(channels))
			matchContext := dispatcharr.WithMatchProgress(r.Context(), func(done, total int) {
				s.setMatchProgress("matching", done, total)
			})
			matches, version, fetchErr = matcher(matchContext, dispatchConfig.Fingerprint(), country, channels, streams, nil)
			s.setMatchProgress("finishing", len(channels), len(channels))
			failureMessage = "Matching failed. Check that Python 3 is installed (LINEUPARR_MATCHER_PYTHON), or retry with a smaller stream inventory if the match exceeded five minutes."
		}
		if fetchErr != nil {
			invalidated := s.invalidateRefreshLifecycle(dispatchConfig, lineupConfig, admissionInputs, reviewState)
			if invalidated {
				reviewState = s.lineup.builder.ReviewStateToken()
				admissionInputs = s.lineup.reviewInputsRevision()
				draft, lineupConfig, _, ok = s.lineup.buildDraft(w, r)
				if !ok {
					return dispatcharrReviewBuild{}, false
				}
				channels, includedTargets = dispatcharrSnapshotChannels(draft)
				digest = dispatcharrInputDigest(channels)
			}
			lifecycle = lineuparrbuilder.LifecycleResult{Status: "deferred", Reason: "Refresh failed; lifecycle choices preserved"}
			s.rememberLifecycle(lineupConfig.Fingerprint(), dispatchConfig.Fingerprint(), lifecycle)
			// The previous complete snapshot is retained. No partial results are published.
			if snapshot.dispatcharrFingerprint != dispatchConfig.Fingerprint() || snapshot.lineupFingerprint != lineupConfig.Fingerprint() || snapshot.digest != digest || snapshot.fetchedAt.IsZero() {
				http.Error(w, failureMessage, http.StatusBadGateway)
				return dispatcharrReviewBuild{}, false
			}
			snapshot.warning = failureMessage + " Showing the last completed stream review."
		} else {
			currentDraft, currentLineup, currentInputs, valid := s.lineup.buildDraft(w, r)
			if !valid {
				s.invalidateRefreshLifecycle(dispatchConfig, lineupConfig, admissionInputs, reviewState)
				return dispatcharrReviewBuild{}, false
			}
			currentChannels, currentIncluded := dispatcharrSnapshotChannels(currentDraft)
			currentDispatch, connected := s.config.Get()
			if !connected || currentDispatch.Fingerprint() != dispatchConfig.Fingerprint() || currentLineup.Fingerprint() != lineupConfig.Fingerprint() || !dispatcharrInputsSubset(currentChannels, channels) {
				s.invalidateRefreshLifecycle(dispatchConfig, lineupConfig, admissionInputs, reviewState)
				http.Error(w, "The lineup or connection changed during refresh; refresh streams again", http.StatusConflict)
				return dispatcharrReviewBuild{}, false
			}
			lifecyclePlan, lifecycle = s.prepareRefreshLifecycle(r.Context(), dispatchConfig, lineupConfig, reviewState, currentDraft, streams)
			if lifecyclePlan != nil {
				if s.lifecycleStageCheck != nil {
					if err := s.lifecycleStageCheck("projection"); err != nil {
						http.Error(w, "Lifecycle projection failed; choices preserved", 500)
						return dispatcharrReviewBuild{}, false
					}
				}
				reader = lifecyclePlan
				staged, err := reader.BuildCaptured(r.Context(), lineuparrbuilder.LineupContext{SourceFingerprint: lineupConfig.Fingerprint(), Country: lineupConfig.Gracenote.Country, PostalCode: lineupConfig.Gracenote.PostalCode, ProviderName: lineupConfig.Gracenote.ProviderName, LineupID: lineupConfig.Gracenote.LineupID}, copyReviewInputs(currentInputs), currentDraft.SourceCapture)
				if err != nil {
					http.Error(w, "Unable to stage lifecycle projection; choices preserved", 500)
					return dispatcharrReviewBuild{}, false
				}
				currentDraft = staged
				currentDraft.ResetGeneration = reader.ResetGeneration()
				currentDraft.PublicationGeneration = reader.PublicationGeneration()
				currentChannels, currentIncluded = dispatcharrSnapshotChannels(currentDraft)
				if !dispatcharrInputsSubset(currentChannels, channels) {
					http.Error(w, "Lifecycle changed primary inputs; choices preserved", 409)
					return dispatcharrReviewBuild{}, false
				}
				admissionInputs.choices = reader.ReviewInputToken()
			}
			draft = currentDraft
			generation := fmt.Sprintf("%s:%d", digest, time.Now().UnixNano())
			for i := range matches.All {
				matches.All[i].ReviewGeneration = generation
				matches.All[i].Key = fmt.Sprintf("%x", sha256.Sum256([]byte(matches.All[i].Key+generation)))
			}
			snapshot = dispatcharrMatchSnapshot{
				reviewInputs: copyReviewInputs(currentInputs), reviewSources: currentDraft.SourceCapture,
				guide: currentGuide, dispatcharrFingerprint: dispatchConfig.Fingerprint(), lineupFingerprint: lineupConfig.Fingerprint(),
				supplementalInputs: admissionInputs, supplementalBound: true, channels: channels, digest: digest, candidates: matches.All, identityStreams: identityStreams, safeStreams: copySafeStreams(streams), streamCount: len(streams), inventoryDigest: inventoryDigest, fetchedAt: time.Now().UTC(), version: version,
			}
			includedTargets = currentIncluded
			snapshot.channels = currentChannels
			snapshot.digest = dispatcharrInputDigest(currentChannels)
			digest = snapshot.digest
		}
	}
	capturedSnapshot := snapshotIdentity(snapshot)
	capturedInventory := s.inventoryObservationToken()
	resetGeneration := reader.ResetGeneration()
	currentDispatch, connected := s.config.Get()
	if !connected || currentDispatch.Fingerprint() != dispatchConfig.Fingerprint() {
		http.Error(w, "The Dispatcharr connection changed; reload match review", http.StatusConflict)
		return dispatcharrReviewBuild{}, false
	}
	validSnapshot := (snapshot.guide == nil || snapshot.guide == s.lineup.state.Get()) && snapshot.dispatcharrFingerprint == dispatchConfig.Fingerprint() && snapshot.lineupFingerprint == lineupConfig.Fingerprint() && snapshot.digest == digest && !snapshot.fetchedAt.IsZero()
	warning := snapshot.warning
	if validSnapshot && s.inventoryDrift(snapshot) {
		warning = "Observed Dispatcharr inventory changed. Refresh streams and regenerate JSON; the previous review is stale."
	}
	if !validSnapshot {
		warning = "Refresh required to match streams to the included channels. Press Refresh streams."
		snapshot.streamCount = 0
		snapshot.fetchedAt = time.Time{}
	}
	stored := reader.MatchDecisions(lineupConfig.Fingerprint())
	matcherDecisions := make(map[string]dispatcharr.Decision, len(stored))
	for _, decision := range stored {
		if decision.MatcherVersion != lineuparrmatcher.Revision {
			warning = strings.TrimSpace(warning + " Some saved reviews use an older matcher. Undo and refresh to review them with the current matcher.")
			break
		}
	}
	for key, decision := range stored {
		// Preserve the established manual review/history behavior across auth changes.
		if !includedTargets[decision.ChannelID] {
			continue
		}
		matcherDecisions[key] = dispatcharr.Decision{
			ReviewKind: decision.ReviewKind, Key: key, Decision: decision.Decision, Source: decision.DispatcharrFingerprint,
			StreamHash: decision.StreamFingerprint, ChannelID: decision.ChannelID, StreamName: decision.StreamName,
			NormalizedAlias: decision.NormalizedAlias,
		}
	}
	history, confirmed, denied := groupReviewDecisions(stored)
	for i := range history {
		c := builderChannelIdentity(draft, history[i].ChannelID)
		history[i].ChannelDisplayName, history[i].ChannelCallSign = reviewDisplayName(c), c.CallSign
	}
	if validSnapshot {
		annotateUnsupportedConfirmations(history, snapshot.candidates, snapshot.identityStreams)
	}
	if len(history) > dispatcharrReviewMaxLimit {
		history = history[:dispatcharrReviewMaxLimit]
	}

	matches := dispatcharr.CandidateSet{}
	automatic := automaticMatchView{Rows: []automaticMatchRow{}}
	var derived dispatcharr.AutomaticResult
	if s.lineup.automaticProjection != nil {
		if lifecyclePlan != nil {
			s.projectAutomaticExclusionsFrom(draft, lineupConfig, snapshot, reader, admissionInputs)
			automatic, derived = s.automaticViewFrom(draft, lineupConfig, snapshot, reader)
		} else {
			automatic, derived = s.automaticView(draft, lineupConfig, snapshot)
		}
	}
	if validSnapshot {
		classified := append([]dispatcharr.Candidate(nil), snapshot.candidates...)
		classifyReviewCandidates(classified, automatic)
		matches.All = dispatcharr.FilterSnapshotCandidates(classified, includedTargets, matcherDecisions)
	}
	if s.lineup.automaticProjection != nil {
		// Legacy group decisions use a lossy normalized alias. An unresolved
		// new raw constituent must still be available for an explicit decision.
		present := map[string]bool{}
		for _, c := range matches.All {
			present[c.Key] = true
		}
		for _, row := range derived.Rows {
			if row.PendingReview && !row.Conflict && row.ManualDecision == "" && !present[row.Candidate.Key] {
				c := row.Candidate
				c.ReviewKind = reviewCandidateKind(c.Score, true)
				matches.All = append(matches.All, c)
				present[row.Candidate.Key] = true
			}
		}
		kept := matches.All[:0]
		reasons := map[string]string{}
		for _, row := range automatic.Rows {
			if row.PendingReview && !row.Conflict {
				reasons[row.Key] = row.Reason
			}
		}
		for _, c := range matches.All {
			if !automatic.Hidden[c.Key] {
				if reason := reasons[c.Key]; reason != "" {
					c.ReviewWarning = "Manual feed review required: " + reason
				}
				kept = append(kept, c)
			}
		}
		matches.All = kept
	}
	matches.All = filterPreviouslyReviewedSupplemental(matches.All, draft, lineupConfig.Fingerprint(), dispatchConfig.Fingerprint(), s.lineup.builder.SupplementalDecisions(lineupConfig.Fingerprint()))
	for i := range matches.All {
		c := &matches.All[i]
		channel := builderChannelIdentity(draft, c.ChannelID)
		c.ChannelDisplayName = reviewDisplayName(channel)
		c.ChannelCallSign = channel.CallSign
	}
	if s.cache.queueProjection != nil {
		s.cache.queueProjection()
	}
	allGroups := dispatcharr.GroupCandidates(matches.All)
	groups := attachDispatcharrAlternatives(allGroups, allGroups)

	visible := groups
	if len(visible) > visibleLimit {
		visible = visible[:visibleLimit]
	}
	status := "refresh-required"
	if validSnapshot {
		status = "current"
		if warning != "" {
			status = "stale"
		}
	}
	// A concurrent read may inspect the last snapshot while a refresh runs, but
	// cannot represent that previous result as completed current work. The force
	// request itself has already completed its fetch/match before reaching here.
	s.progressMu.Lock()
	refreshing := s.progress.Stage != "" && s.progress.Stage != "idle"
	s.progressMu.Unlock()
	if refreshing && !force {
		status = "refreshing"
	}
	admitCurrent := validSnapshot && !s.inventoryDrift(snapshot)
	supplemental, supplementalGroups := s.buildSupplementalReviewFrom(draft, lineupConfig, snapshot, admissionInputs, derived, admitCurrent, dispatcharrReviewMaxLimit, reader)
	response := dispatcharrReviewResponse{
		Lifecycle:    lifecycle,
		Supplemental: supplemental, SupplementalImpact: s.impactResponse(),
		Automatic: automatic, ReviewStatus: status, Coverage: s.reviewCoverage(channels, snapshot, validSnapshot),
		StreamCount: snapshot.streamCount, CandidateCount: len(groups), CandidateStreamCount: len(matches.All), ConfirmedCount: confirmed, DeniedCount: denied,
		FetchedAt: snapshot.fetchedAt, Cached: !force || snapshot.warning != "", Warning: warning, VisibleLimit: visibleLimit, Candidates: visible, Decisions: history,
	}
	// Build the single ordered union before applying its one visible limit.
	// Internal origin/persistence envelopes remain distinct; unscored rows do not
	// acquire a fabricated primary score.
	current, feeds, codes := reviewIdentityCatalog(draft, lineupConfig)
	// automaticView may reuse an immutable cached slice across concurrent GETs.
	// Presentation enrichment belongs to this response, never that shared cache.
	response.Automatic.Rows = append([]automaticMatchRow(nil), response.Automatic.Rows...)
	for i := range response.Automatic.Rows {
		row := &response.Automatic.Rows[i]
		c := current[row.ChannelID]
		row.ChannelDisplayName, row.ChannelCallSign = reviewDisplayName(c), c.CallSign
		row.reviewIdentity = presentReviewIdentity(c, []string{row.StreamName}, feeds, codes)
	}
	response.ReviewItems = []any{}
	response.ReviewedItems = []any{}
	rawCandidates := map[string]dispatcharr.Candidate{}
	for _, c := range matches.All {
		rawCandidates[c.Key] = c
	}
	for _, g := range groups {
		g = exactReviewGroupNames(g, rawCandidates)
		response.ReviewItems = append(response.ReviewItems, enrichReviewGroup(g, current, feeds, codes))
	}
	for i := range supplementalGroups {
		g := &supplementalGroups[i]
		g.reviewIdentity = presentReviewIdentity(current[g.ChannelID], g.StreamNames, feeds, codes)
		response.ReviewItems = append(response.ReviewItems, *g)
	}
	if !queueOnly && admitCurrent && snapshot.warning == "" {
		response.Coverage.MissingConfirmations = missingReviewChoices(draft, snapshot, capturedInventory, stored, s.lineup.builder.SupplementalDecisions(lineupConfig.Fingerprint()))
	}
	response.CandidateCount = len(response.ReviewItems)
	if queueOnly {
		if !s.saveWhileCurrent(dispatchConfig, lineupConfig, func() error {
			return s.commitAdmittedDecision(reviewAdmission{inputs: admissionInputs}, func() error {
				return s.lineup.builder.WhileReviewState(reviewState, func() error {
					return s.whileAdmissionSnapshot(reviewAdmission{snapshot: queueSnapshot, inventory: capturedInventory}, r.Context().Err)
				})
			})
		}, w) {
			return dispatcharrReviewBuild{}, false
		}
		return dispatcharrReviewBuild{response: response}, true
	}

	response.CandidateStreamCount += supplemental.CandidateStreamCount
	response.ConfirmedCount += supplemental.ConfirmedCount
	response.DeniedCount += supplemental.DeniedCount
	if len(response.ReviewItems) > visibleLimit {
		response.ReviewItems = response.ReviewItems[:visibleLimit]
	}
	for i := range history {
		history[i].reviewIdentity = presentReviewIdentity(current[history[i].ChannelID], history[i].StreamNames, feeds, codes)
	}
	type savedItem struct {
		at   time.Time
		item any
	}
	saved := []savedItem{}
	for _, g := range history {
		saved = append(saved, savedItem{g.UpdatedAt, g})
	}
	for _, g := range supplemental.Decisions {
		g.reviewIdentity = presentReviewIdentity(current[g.ChannelID], g.StreamNames, feeds, codes)
		saved = append(saved, savedItem{g.UpdatedAt, g})
	}
	sort.SliceStable(saved, func(i, j int) bool { return saved[i].at.After(saved[j].at) })
	for _, g := range saved {
		response.ReviewedItems = append(response.ReviewedItems, g.item)
	}
	if lifecyclePlan != nil && s.lifecycleStageCheck != nil {
		if err := s.lifecycleStageCheck("publication"); err != nil {
			http.Error(w, "Lifecycle publication preparation failed; choices preserved", 500)
			return dispatcharrReviewBuild{}, false
		}
	}
	// Validate all captured generations together, after expensive computation.
	// Response data and admission become current at this publication point.
	if !s.saveWhileCurrent(dispatchConfig, lineupConfig, func() error {
		return s.commitAdmittedDecision(reviewAdmission{inputs: admissionInputs}, func() error {
			publish := func(write func() error) error {
				s.reviewMu.Lock()
				defer s.reviewMu.Unlock()
				s.cache.mu.Lock()
				defer s.cache.mu.Unlock()
				if snapshotIdentity(s.snapshot) != expectedSnapshot || s.cache.observationTokenLocked() != capturedInventory {
					return lineuparrbuilder.ErrStaleReview
				}
				if err := r.Context().Err(); err != nil {
					return err
				}
				if err := write(); err != nil {
					return err
				}
				// No fallible work follows the durable commit.
				s.snapshot = snapshot
				if lifecyclePlan != nil {
					s.retireLifecycleOperationsLocked(lifecyclePlan.RetiredKeys())
				}
				s.cacheCandidatesLocked(dispatchConfig.Fingerprint(), lineupConfig.Fingerprint(), matches.All)
				scope := reviewOperationScope(configurationToken(lineupConfig), dispatchConfig.Fingerprint(), capturedSnapshot, capturedInventory, resetGeneration, currentGuide)
				response.OperationScope = scope
				if admitCurrent {
					response.DecisionTokens = s.publishAdmissionLocked(admissionInputs, capturedSnapshot, capturedInventory, scope, matches.All)
					if supplemental.Status == "current" || supplemental.Status == "incomplete" {
						for k, t := range s.publishSupplementalLocked(admissionInputs, capturedSnapshot, capturedInventory, scope, supplementalGroups) {
							response.DecisionTokens[k] = t
						}
					}
				}
				return nil
			}
			if lifecyclePlan != nil {
				return s.lineup.builder.CommitLifecycle(r.Context(), lifecyclePlan, publish)
			}
			return s.lineup.builder.WhileReviewState(reviewState, func() error { return publish(func() error { return nil }) })
		})
	}, w) {
		return dispatcharrReviewBuild{}, false
	}
	if force {
		s.rememberLifecycle(lineupConfig.Fingerprint(), dispatchConfig.Fingerprint(), lifecycle)
	}
	if lifecyclePlan != nil {
		lifecycleCommitted = true
		s.lifecycleMu.Lock()
		s.lifecycleUnsafe = false
		s.lifecycleMu.Unlock()
	}
	return dispatcharrReviewBuild{response: response, candidates: matches.All, dispatchConfig: dispatchConfig, lineupConfig: lineupConfig}, true
}

func dispatcharrVisibleLimit(r *http.Request) (int, error) {
	value := strings.TrimSpace(r.URL.Query().Get("limit"))
	if value == "" {
		return dispatcharrReviewLimit, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > dispatcharrReviewMaxLimit {
		return 0, fmt.Errorf("review limit must be between 1 and %d", dispatcharrReviewMaxLimit)
	}
	return limit, nil
}

func attachDispatcharrAlternatives(primary, all []dispatcharr.CandidateGroup) []dispatcharr.CandidateGroup {
	byKey := make(map[string]dispatcharr.CandidateGroup, len(all))
	byAlias := make(map[string][]dispatcharr.CandidateGroup)
	for _, group := range all {
		byKey[group.Key] = group
		byAlias[group.NormalizedAlias] = append(byAlias[group.NormalizedAlias], group)
	}
	for index := range primary {
		current := primary[index]
		if complete, ok := byKey[current.Key]; ok {
			primary[index] = complete
		}
		if current.MinimumScore >= 95 {
			continue
		}
		for _, alternate := range byAlias[current.NormalizedAlias] {
			if alternate.Key != current.Key {
				primary[index].Alternatives = append(primary[index].Alternatives, alternate)
			}
		}
	}
	return primary
}

func groupReviewDecisions(stored map[string]lineuparrbuilder.MatchDecision) ([]dispatcharrReviewDecision, int, int) {
	groups := make(map[string]*dispatcharrReviewDecision)
	for _, decision := range stored {
		normalized := strings.TrimSpace(decision.NormalizedAlias)
		if normalized == "" {
			normalized = dispatcharr.NormalizeAliasName(decision.StreamName)
		}
		normalized = dispatcharr.ReviewIdentity(decision.StreamName, normalized)
		key := strings.Join([]string{decision.Decision, decision.ChannelID, normalized, decision.ReviewKind}, "\x00")
		group := groups[key]
		if group == nil {
			group = &dispatcharrReviewDecision{
				Key: decision.Key, Decision: decision.Decision,
				ChannelID: decision.ChannelID, ChannelNumber: decision.ChannelNumber, ChannelName: decision.ChannelName,
				StreamID: decision.StreamID, StreamName: decision.StreamName, TVGID: decision.TVGID,
				M3UAccountID: decision.M3UAccountID, Score: decision.Score, Reason: decision.Reason, UpdatedAt: decision.UpdatedAt,
			}
			groups[key] = group
		}
		group.StreamCount++
		group.StreamNames = appendExactReviewName(group.StreamNames, decision.StreamName)
		group.TVGIDs = appendUniqueReviewString(group.TVGIDs, decision.TVGID)
		group.M3UAccountIDs = appendUniqueReviewInt64(group.M3UAccountIDs, decision.M3UAccountID)
		if decision.UpdatedAt.After(group.UpdatedAt) {
			group.Key = decision.Key
			group.StreamID = decision.StreamID
			group.StreamName = decision.StreamName
			group.TVGID = decision.TVGID
			group.M3UAccountID = decision.M3UAccountID
			group.Score = decision.Score
			group.Reason = decision.Reason
			group.UpdatedAt = decision.UpdatedAt
		}
	}
	history := make([]dispatcharrReviewDecision, 0, len(groups))
	confirmed := 0
	denied := 0
	for _, group := range groups {
		sort.Slice(group.M3UAccountIDs, func(i, j int) bool { return group.M3UAccountIDs[i] < group.M3UAccountIDs[j] })
		sort.Slice(group.StreamNames, func(i, j int) bool {
			return strings.ToLower(group.StreamNames[i]) < strings.ToLower(group.StreamNames[j])
		})
		sort.Slice(group.TVGIDs, func(i, j int) bool { return strings.ToLower(group.TVGIDs[i]) < strings.ToLower(group.TVGIDs[j]) })
		history = append(history, *group)
		if group.Decision == "confirmed" {
			confirmed++
		} else if group.Decision == "denied" {
			denied++
		}
	}
	sort.SliceStable(history, func(i, j int) bool { return history[i].UpdatedAt.After(history[j].UpdatedAt) })
	return history, confirmed, denied
}

func appendUniqueReviewString(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return values
	}
	for _, existing := range values {
		if strings.EqualFold(existing, value) {
			return values
		}
	}
	return append(values, value)
}

func appendUniqueReviewInt64(values []int64, value int64) []int64 {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func (s *dispatcharrServer) cacheCandidates(dispatchFingerprint, lineupFingerprint string, candidates []dispatcharr.Candidate) {
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	s.cacheCandidatesLocked(dispatchFingerprint, lineupFingerprint, candidates)
}
func (s *dispatcharrServer) cacheCandidatesLocked(dispatchFingerprint, lineupFingerprint string, candidates []dispatcharr.Candidate) {
	byKey := make(map[string]dispatcharr.Candidate, len(candidates))
	for _, candidate := range candidates {
		byKey[candidate.Key] = candidate
	}
	groups := make(map[string][]string)
	for _, group := range dispatcharr.GroupCandidates(candidates) {
		groups[group.Key] = append([]string(nil), group.CandidateKeys...)
	}
	s.review = dispatcharrCandidateCache{dispatcharrFingerprint: dispatchFingerprint, lineupFingerprint: lineupFingerprint, candidates: byKey, groups: groups}
}

func (s *dispatcharrServer) cachedCandidate(dispatchFingerprint, lineupFingerprint, key string) (dispatcharr.Candidate, bool) {
	s.reviewMu.RLock()
	defer s.reviewMu.RUnlock()
	if s.review.dispatcharrFingerprint != dispatchFingerprint || s.review.lineupFingerprint != lineupFingerprint {
		return dispatcharr.Candidate{}, false
	}
	candidate, ok := s.review.candidates[key]
	return candidate, ok
}

func (s *dispatcharrServer) cachedCandidateGroup(dispatchFingerprint, lineupFingerprint, key string) ([]dispatcharr.Candidate, bool) {
	s.reviewMu.RLock()
	defer s.reviewMu.RUnlock()
	if s.review.dispatcharrFingerprint != dispatchFingerprint || s.review.lineupFingerprint != lineupFingerprint {
		return nil, false
	}
	keys, ok := s.review.groups[key]
	if !ok || len(keys) == 0 {
		return nil, false
	}
	result := make([]dispatcharr.Candidate, 0, len(keys))
	for _, candidateKey := range keys {
		candidate, exists := s.review.candidates[candidateKey]
		if !exists {
			return nil, false
		}
		result = append(result, candidate)
	}
	return result, true
}

func (s *dispatcharrServer) removeCachedCandidate(dispatchFingerprint, lineupFingerprint, key string) {
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	if s.review.dispatcharrFingerprint == dispatchFingerprint && s.review.lineupFingerprint == lineupFingerprint {
		delete(s.review.candidates, key)
	}
}

func (s *dispatcharrServer) removeCachedGroup(dispatchFingerprint, lineupFingerprint, key string, candidates []dispatcharr.Candidate) {
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	if s.review.dispatcharrFingerprint != dispatchFingerprint || s.review.lineupFingerprint != lineupFingerprint {
		return
	}
	delete(s.review.groups, key)
	for _, candidate := range candidates {
		delete(s.review.candidates, candidate.Key)
	}
}

func (s *dispatcharrServer) clearCandidateCache() {
	s.interruptImpact()
	s.reviewMu.Lock()
	s.review = dispatcharrCandidateCache{}
	s.admission = reviewAdmission{}
	s.snapshot = dispatcharrMatchSnapshot{}
	s.operations = nil
	s.operationScope = ""
	s.reviewMu.Unlock()
}

func (s *dispatcharrServer) saveWhileCurrent(dispatchConfig dispatcharr.Config, lineupConfig appconfig.Config, update func() error, w http.ResponseWriter) bool {
	lineupCurrent := false
	dispatchCurrent, err := s.config.WhileCurrent(dispatchConfig.Fingerprint(), func() error {
		var innerErr error
		lineupCurrent, innerErr = s.lineup.store.WhileConfiguration(lineupConfig, update)
		return innerErr
	})
	if err != nil {
		if errors.Is(err, lineuparrbuilder.ErrStaleReview) {
			http.Error(w, err.Error(), http.StatusConflict)
			return false
		}
		if errors.Is(err, lineuparrbuilder.ErrMatchChannelExcluded) {
			http.Error(w, "The lineup channel is excluded; reload match review", http.StatusConflict)
			return false
		}
		http.Error(w, "Unable to save match review: "+err.Error(), http.StatusBadRequest)
		return false
	}
	if !dispatchCurrent || !lineupCurrent {
		http.Error(w, "A source changed while saving; reload match review", http.StatusConflict)
		return false
	}
	return true
}

func (c *dispatcharrStreamCache) get(ctx context.Context, client dispatcharrAPI, config dispatcharr.Config, force bool) ([]dispatcharr.Stream, time.Time, bool, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fingerprint := config.Fingerprint()
	if !force && c.fingerprint == fingerprint && !c.fetchedAt.IsZero() && time.Since(c.fetchedAt) < dispatcharrStreamCacheAge {
		return append([]dispatcharr.Stream(nil), c.streams...), c.fetchedAt, true, "", nil
	}
	streams, err := client.Streams(ctx, config)
	if err != nil {
		if c.fingerprint == fingerprint && !c.fetchedAt.IsZero() {
			return append([]dispatcharr.Stream(nil), c.streams...), c.fetchedAt, true, "The latest Dispatcharr refresh failed. Review is using the last successful stream list.", nil
		}
		return nil, time.Time{}, false, "", err
	}
	c.fingerprint = fingerprint
	c.fetchedAt = time.Now().UTC()
	c.streams = append([]dispatcharr.Stream(nil), streams...)
	c.digest = streamInventoryDigest(streams)
	return streams, c.fetchedAt, false, "", nil
}

// Observe only metadata returned by an explicit successful fetch. Reads never
// fetch inventory; retaining this observation fences an older matching snapshot
// if the subsequent matcher fails or has not completed yet.
func (c *dispatcharrStreamCache) observe(fingerprint string, streams []dispatcharr.Stream) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fingerprint = fingerprint
	c.fetchedAt = time.Now().UTC()
	c.streams = append([]dispatcharr.Stream(nil), streams...)
	c.digest = streamInventoryDigest(streams)
}

func (c *dispatcharrStreamCache) clear() {
	c.mu.Lock()
	c.fingerprint = ""
	c.fetchedAt = time.Time{}
	c.streams = nil
	c.digest = ""
	c.mu.Unlock()
}

// Snapshot inputs omit evidence generated by review decisions: confirmation and
// Undo only filter existing pairs. Removals reuse the remaining pairs; additions
// require an explicit refresh against the new set of included channels.
func dispatcharrSnapshotChannels(draft *lineuparrbuilder.Draft) ([]dispatcharr.MatchChannel, map[string]bool) {
	channels := make([]dispatcharr.MatchChannel, 0, len(draft.Channels))
	included := make(map[string]bool)
	for _, c := range draft.Channels {
		included[c.ID] = c.Included
		if !c.Included {
			continue
		}
		aliases := make([]string, 0)
		for _, evidence := range c.AliasEvidence {
			for _, source := range evidence.Sources {
				if source != "dispatcharr-confirmed" && source != "dispatcharr-denied" && source != "dispatcharr-supplemental" {
					aliases = append(aliases, evidence.Value)
					break
				}
			}
		}
		sort.Strings(aliases)
		channels = append(channels, dispatcharr.MatchChannel{ID: c.ID, Number: c.Number, Name: c.Name, Aliases: aliases, EPGIDs: []string{c.StationID}})
	}
	sort.Slice(channels, func(i, j int) bool { return channels[i].ID < channels[j].ID })
	return channels, included
}
func dispatcharrInputDigest(channels []dispatcharr.MatchChannel) string {
	encoded, _ := json.Marshal(struct {
		Revision string
		Channels []dispatcharr.MatchChannel
	}{lineuparrmatcher.Revision, channels})
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}

func dispatcharrInputsSubset(current, scanned []dispatcharr.MatchChannel) bool {
	if len(current) > len(scanned) {
		return false
	}
	indexed := make(map[string]string, len(scanned))
	for _, c := range scanned {
		indexed[c.ID] = dispatcharrInputDigest([]dispatcharr.MatchChannel{c})
	}
	for _, c := range current {
		if indexed[c.ID] != dispatcharrInputDigest([]dispatcharr.MatchChannel{c}) {
			return false
		}
	}
	return true
}

// Snapshot owns immutable safe matcher fields; pointers must not alias API data.
func copySafeStreams(in []dispatcharr.Stream) []dispatcharr.Stream {
	out := make([]dispatcharr.Stream, len(in))
	copy(out, in)
	for i := range out {
		if in[i].ChannelGroupID != nil {
			v := *in[i].ChannelGroupID
			out[i].ChannelGroupID = &v
		}
		if in[i].StreamChannelNo != nil {
			v := *in[i].StreamChannelNo
			out[i].StreamChannelNo = &v
		}
	}
	return out
}
