package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"time"

	"github.com/daniel-widrick/GraceNoteScraper/appconfig"
	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
	matcher "github.com/daniel-widrick/GraceNoteScraper/lineuparr_matcher"
)

type supplementalImpactPhysical struct {
	Name      string `json:"name"`
	AccountID int64  `json:"accountId"`
	StreamID  int64  `json:"streamId"`
}
type supplementalImpactRow struct {
	ChannelID          string                       `json:"channelId"`
	ChannelName        string                       `json:"channelName"`
	ChannelNumber      string                       `json:"channelNumber"`
	Selected           []supplementalImpactPhysical `json:"selected"`
	Matched            []supplementalImpactPhysical `json:"matched"`
	Extra              []supplementalImpactPhysical `json:"extra"`
	Missed             []supplementalImpactPhysical `json:"missed"`
	ProtectedConflicts []string                     `json:"protectedConflicts"`
	SameNameConflicts  []string                     `json:"sameNameConflicts"`
	Unavailable        []string                     `json:"unavailable,omitempty"`
	NoMatch            bool                         `json:"noMatch,omitempty"`
	Recheck            []supplementalImpactPhysical `json:"recheck,omitempty"`
}
type supplementalImpactResponse struct {
	FindingsStale    bool                    `json:"findingsStale,omitempty"`
	Unresolved       bool                    `json:"unresolved"`
	ID               string                  `json:"id"`
	Fingerprint      string                  `json:"fingerprint"`
	JSONHash         string                  `json:"jsonHash"`
	InventoryHash    string                  `json:"inventoryHash"`
	ConsumerRevision string                  `json:"consumerRevision"`
	Profile          string                  `json:"profile"`
	State            string                  `json:"state"`
	Completed        int                     `json:"completed"`
	Total            int                     `json:"total"`
	CheckedAt        time.Time               `json:"checkedAt,omitempty"`
	Rows             []supplementalImpactRow `json:"rows"`
	Message          string                  `json:"message"`
}
type supplementalImpactJob struct {
	response                                                supplementalImpactResponse
	inputs                                                  reviewInputsRevision
	snapshot, inventory, state, connection, exportNameToken string
	cancel                                                  context.CancelFunc
	done                                                    chan struct{}
	reset                                                   uint64
}

func (s *dispatcharrServer) impactCurrent(job *supplementalImpactJob) bool {
	if job == nil || job.reset != s.lineup.builder.ResetGeneration() || job.inputs != s.lineup.reviewInputsRevision() || job.state != s.lineup.builder.ReviewStateToken() || job.inventory != s.inventoryObservationToken() || (job.exportNameToken != "" && job.exportNameToken != s.lineup.builder.ExportNameToken()) {
		return false
	}
	conn, connected := s.config.Get()
	if !connected || conn.Fingerprint() != job.connection {
		return false
	}
	s.reviewMu.RLock()
	snapshot := snapshotIdentity(s.snapshot)
	s.reviewMu.RUnlock()
	return snapshot == job.snapshot
}
func (s *dispatcharrServer) impactResponse() supplementalImpactResponse {
	s.impactMu.Lock()
	job := s.impact
	lifecycle := s.impactLifecycle
	var response supplementalImpactResponse
	if job != nil {
		response = job.response
	}
	if (lifecycle != "" || response.State == "running") && s.impactCompleted != nil && job != s.impactCompleted {
		response.Rows = append([]supplementalImpactRow(nil), s.impactCompleted.response.Rows...)
		response.FindingsStale = true
	}
	s.impactMu.Unlock()
	if lifecycle != "" {
		response.State = lifecycle
		response.Message = "Validating saved choices in the background. You can continue reviewing or generate the lineup."
		switch lifecycle {
		case "checking-queue":
			response.Message = "Checking for remaining review cards before final validation."
		case "waiting-cards":
			response.Message = "Review remaining cards before final validation."
			response.FindingsStale = true
		case "refresh-required":
			response.Message = "Refresh streams to rebuild the current review before final validation."
		case "stale":
			response.Message = "Review inputs changed during the check. Review remaining cards, or run Final check when none remain."
			response.FindingsStale = true
		case "failed":
			response.Message = "Could not check the current review queue. Review remaining cards, or run Final check to retry."
		case "check-needed":
			response.Message = "Undo saved. Review any remaining cards, or run Final check when no cards remain."
			response.FindingsStale = true
		}
		return response
	}
	if job == nil {
		return s.canonicalImpactStatus(supplementalImpactResponse{State: "idle", Profile: dispatcharr.ImpactProfile, Message: "No saved name effects require validation. Generation remains available."})
	}
	if response.State != "idle" && response.State != "refresh-required" && !(response.State == "failed" && response.ID == "") && !s.impactCurrent(job) {
		response.State = "stale"
		response.Message = "Inputs or decisions changed. This prior impact is stale; validation requires current inputs. Reload review to recover a failed check, or Refresh streams if the inventory changed. Future inventory is not protected."
	}
	return s.canonicalImpactStatus(response)
}
func (s *dispatcharrServer) handleSupplementalImpact(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		writeLineuparrJSON(w, 200, s.impactResponse())
		return
	}
	if r.Method == http.MethodDelete {
		var body struct {
			ID string `json:"id"`
		}
		if !requireJSONContentType(w, r) || !decodeLineuparrRequest(w, r, &body) {
			return
		}
		s.impactMu.Lock()
		job := s.impact
		if job == nil || job.response.ID != body.ID {
			s.impactMu.Unlock()
			http.Error(w, "Impact job was superseded", 409)
			return
		}
		if job.response.State == "running" {
			job.cancel()
			job.response.State = "cancelled"
			job.response.Message = "Impact cancelled; no decisions or export changed. Check again when ready."
		}
		response := job.response
		s.impactMu.Unlock()
		writeLineuparrJSON(w, 200, response)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", 405)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	s.impactMu.Lock()
	automatic := s.impactSignal != nil
	if !automatic && s.impactLifecycle == "check-needed" {
		s.impactLifecycle = ""
	}
	s.impactMu.Unlock()
	if automatic {
		s.recoverImpact()
		writeLineuparrJSON(w, 202, s.impactResponse())
		return
	}
	s.startSupplementalImpact(w, r, false)
}

// Both automatic validation and explicit API recovery share this exact consumer
// preparation. Ordinary reads never call it. The return value differentiates
// an incompatible captured snapshot from a conflict in the prepared proof.
func (s *dispatcharrServer) startSupplementalImpact(w http.ResponseWriter, r *http.Request, automatic bool) (requiresRefresh bool) {
	s.impactLaunchMu.Lock()
	defer s.impactLaunchMu.Unlock()
	if automatic && !s.impactGateCurrent(r.Context()) {
		http.Error(w, "Empty review proof was superseded", 409)
		return false
	}
	s.impactMu.Lock()
	refreshing := s.impactRefreshes > 0 || (automatic && s.impactLifecycle == "check-needed")
	s.impactMu.Unlock()
	if refreshing {
		http.Error(w, "Primary refresh has priority", 409)
		return false
	}
	inputs := s.lineup.reviewInputsRevision()
	state := s.lineup.builder.ReviewStateToken()
	exportNameToken := s.lineup.builder.ExportNameToken()
	config, configured, _ := s.lineup.store.Get()
	conn, connected := s.config.Get()
	s.reviewMu.RLock()
	snapshot := s.snapshot
	s.reviewMu.RUnlock()
	var draft *builder.Draft
	var ok bool
	if automatic {
		// Reject missing/stale inventory before any draft work. Automatic validation
		// never enters the ordinary builder's optional-source acquisition path.
		if !configured || !connected || !s.automaticImpactSnapshotCurrent(snapshot, inputs, config, conn) || snapshot.reviewSources == nil || snapshot.reviewInputs == nil {
			http.Error(w, "Refresh streams before validating saved names against current captured inputs", 409)
			return true
		}
		draft, ok = s.buildCapturedImpactDraft(w, r, snapshot, config, inputs, state)
	} else {
		draft, config, _, ok = s.lineup.buildDraft(w, r)
	}
	if !ok {
		return false
	}
	// Validate the exact outgoing names and aliases, not only the internal
	// names used by the 70% review snapshot.
	if err := s.lineup.builder.ProjectCustomNames(draft, config.Fingerprint()); err != nil || exportNameToken != s.lineup.builder.ExportNameToken() {
		http.Error(w, "Export names changed while preparing validation; reload review", http.StatusConflict)
		return false
	}
	channels, _ := dispatcharrSnapshotChannels(draft)
	if !connected || !s.automaticImpactSnapshotCurrent(snapshot, inputs, config, conn) || !dispatcharrInputsSubset(channels, snapshot.channels) {
		http.Error(w, "Refresh streams before validating saved names against a current successful inventory", 409)
		return true
	}

	// Actual JSON serialization is the consumer boundary. Remove only additions
	// attributed to this origin for the protected baseline; keep prior primary data.
	bytes, _ := json.Marshal(draft)
	var baseline builder.Draft
	_ = json.Unmarshal(bytes, &baseline)
	for i := range baseline.Channels {
		c := &baseline.Channels[i]
		remove := func(values, added []string) []string {
			set := map[string]bool{}
			for _, v := range added {
				set[v] = true
			}
			out := []string{}
			for _, v := range values {
				if !set[v] {
					out = append(out, v)
				}
			}
			return out
		}
		c.Aliases = remove(c.Aliases, c.SupplementalAliases)
		c.ExcludedAliases = remove(c.ExcludedAliases, c.SupplementalExcludedAliases)
	}
	// The baseline uses internal names; the proposed pass must also prove
	// the effect of default and edited export labels, not only alias changes.
	proposedExport, beforeExport := builder.ExportCustomizedDraft(draft), builder.ExportFromDraft(&baseline)
	// Capture serialization date once, outside the key's scheduling identity.
	proposedExport.Date = snapshot.fetchedAt.UTC().Format("2006-01-02")
	beforeExport.Date = proposedExport.Date
	proposed, _ := json.Marshal(proposedExport)
	before, _ := json.Marshal(beforeExport)
	request := dispatcharr.ImpactRequest{Country: draft.CountryCode, Baseline: string(before), Proposed: string(proposed)}
	missingGroups := false
	for _, stream := range snapshot.identityStreams {
		request.Streams = append(request.Streams, dispatcharr.ImpactStream{Name: stream.Name, GroupName: stream.GroupName})
		if stream.GroupName == "" {
			missingGroups = true
		}
	}
	job := &supplementalImpactJob{inputs: inputs, snapshot: snapshotIdentity(snapshot), inventory: s.inventoryObservationToken(), state: state, connection: conn.Fingerprint(), exportNameToken: exportNameToken, reset: s.lineup.builder.ResetGeneration(), done: make(chan struct{})}
	key := supplementalHash([]any{request, job.snapshot, job.inventory, state, job.exportNameToken, configurationToken(config), conn.Fingerprint(), inputs.policy, inputs.index, inputs.tmdb, inputs.choices, fmt.Sprintf("%p", inputs.guide), matcher.Revision, dispatcharr.ImpactProfile, dispatcharr.SupplementalRevision})
	job.response = supplementalImpactResponse{ID: rand.Text(), Fingerprint: key, JSONHash: supplementalHash(json.RawMessage(proposed)), InventoryHash: snapshot.inventoryDigest, ConsumerRevision: matcher.Revision, Profile: dispatcharr.ImpactProfile, State: "running", Rows: []supplementalImpactRow{}, Message: "Checking prospective JSON against the same immutable successful inventory. Ordinary choices remain available."}
	if !s.impactCurrent(job) || (automatic && !s.impactGateCurrent(r.Context())) {
		http.Error(w, "Review changed while preparing impact; retry after your batch", 409)
		return false
	}
	s.impactMu.Lock()
	if old := s.impact; old != nil && old.response.Fingerprint == key && (old.response.State == "running" || old.response.State == "complete") {
		response := old.response
		s.impactMu.Unlock()
		writeLineuparrJSON(w, 200, response)
		return false
	}
	previous := s.impact
	if previous != nil && previous.response.State == "running" {
		previous.cancel()
	}
	parent := s.impactContext
	if parent == nil {
		parent = context.Background()
	}
	if automatic {
		parent = r.Context()
	}
	s.impactMu.Unlock()
	// A replacement may not overlap its predecessor's consumer process.
	if previous != nil && previous.done != nil {
		<-previous.done
	}
	if !s.impactCurrent(job) || parent.Err() != nil || (automatic && !s.impactGateCurrent(r.Context())) {
		http.Error(w, "Review changed while replacing validation", 409)
		return false
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	// Install under the same complete input/state/snapshot fences used at result
	// publication. A save in the gate-to-worker gap cannot lend its new inputs
	// the prior generation's empty proof.
	initialResponse := job.response
	if s.cache.beforeImpactInstall != nil {
		s.cache.beforeImpactInstall()
	}
	install := func() error {
		job.cancel = cancel
		s.impact = job
		return nil
	}
	var installed bool
	if automatic {
		gate, ok := ctx.Value(impactQueueGateKey{}).(impactQueueGate)
		if ok && gate.matchesWork(reviewAdmission{inputs: job.inputs, snapshot: job.snapshot, inventory: job.inventory}, job.state, job.connection) &&
			gate.generation.exportNames == job.exportNameToken && gate.generation.reset == job.reset {
			installed = s.whileImpactGate(ctx, install)
		}
		if !installed {
			http.Error(w, builder.ErrStaleReview.Error(), http.StatusConflict)
		}
	} else {
		installed = s.saveWhileCurrent(conn, config, func() error {
			return s.commitAdmittedDecision(reviewAdmission{inputs: inputs}, func() error {
				return s.lineup.builder.WhileReviewState(state, func() error {
					return s.whileAdmissionSnapshot(reviewAdmission{snapshot: job.snapshot, inventory: job.inventory}, func() error {
						s.impactMu.Lock()
						defer s.impactMu.Unlock()
						return install()
					})
				})
			})
		}, w)
	}
	if !installed {
		cancel()
		return false
	}

	decisions := s.lineup.builder.SupplementalDecisions(config.Fingerprint())
	primary := s.lineup.builder.MatchDecisions(config.Fingerprint())
	run := s.impactRunner
	if run == nil {
		run = s.impactCache.Check
	}
	go func() {
		defer close(job.done)
		defer cancel()
		// Token-only observation cancels invalidated work even for non-HTTP guide/
		// evidence changes. No draft construction or Python runs in this watcher.
		watcherCtx := ctx
		go func() {
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-watcherCtx.Done():
					return
				case <-ticker.C:
					if !s.impactCurrent(job) || (automatic && !s.impactGateCurrent(watcherCtx)) {
						cancel()
						return
					}
				}
			}
		}()
		ctx = dispatcharr.WithMatchProgress(ctx, func(done, total int) {
			s.impactMu.Lock()
			defer s.impactMu.Unlock()
			if s.impact == job && job.response.State == "running" {
				job.response.Completed = done
				job.response.Total = total
			}
		})
		if automatic && !s.impactGateCurrent(ctx) {
			cancel()
		}
		var result dispatcharr.ImpactResult
		err := ctx.Err()
		if err == nil {
			result, err = run(ctx, request)
		}
		current := s.impactCurrent(job) && (!automatic || s.impactGateCurrent(parent))
		rows := []supplementalImpactRow{}
		if err == nil {
			rows = compareSupplementalImpactExports(draft, snapshot.identityStreams, decisions, primary, result, conn.Fingerprint(), beforeExport, proposedExport)
		}
		publish := func() error {
			if s.impact != job || job.response.State != "running" {
				return builder.ErrStaleReview
			}
			if s.cache.beforeImpactPublish != nil {
				s.cache.beforeImpactPublish(cancel)
			}
			if ctx.Err() != nil {
				return builder.ErrStaleReview
			}
			job.response.State = "complete"
			job.response.Rows = rows
			for _, row := range rows {
				if len(row.Extra) > 0 || len(row.Missed) > 0 || len(row.ProtectedConflicts) > 0 || len(row.SameNameConflicts) > 0 {
					job.response.Unresolved = true
				}
			}
			s.impactCompleted = job
			job.response.CheckedAt = time.Now().UTC()
			job.response.Message = "Validated this captured inventory and prospective JSON. Extra names require Confirm/Deny. Equal raw names share account outcomes; future inventory and custom consumer settings remain outside this check."
			if missingGroups {
				job.response.Message += " Some captured streams lack group-country metadata, limiting country-filter coverage."
			}
			return nil
		}
		published := false
		if err == nil && current && automatic {
			published = s.whileImpactGate(ctx, publish)
		} else if err == nil && current {
			// Same configuration → evidence/guide → builder → review/inventory →
			// impact ordering as durable saves. No stale callback can publish a
			// successful result between its currentness check and a newer save.
			published = s.saveWhileCurrent(conn, config, func() error {
				return s.commitAdmittedDecision(reviewAdmission{inputs: job.inputs}, func() error {
					return s.lineup.builder.WhileReviewState(job.state, func() error {
						return s.whileAdmissionSnapshot(reviewAdmission{snapshot: job.snapshot, inventory: job.inventory}, func() error {
							s.impactMu.Lock()
							defer s.impactMu.Unlock()
							return publish()
						})
					})
				})
			}, httptest.NewRecorder())
		}
		if published {
			return
		}
		s.impactMu.Lock()
		defer s.impactMu.Unlock()
		if s.impact != job || job.response.State != "running" {
			return
		}
		job.response.State = "stale"
		job.response.Message = "Inputs changed during validation. Review remaining cards, or run Final check when none remain."
		if current && ctx.Err() != nil {
			job.response.State = "cancelled"
			job.response.Message = "Validation was cancelled before it could publish. Run Final check to retry."
		} else if current && err != nil {
			job.response.State = "failed"
			job.response.Message = "Validation did not complete: " + err.Error() + ". Run Final check to retry. Saved choices and generation remain available."
		}

	}()
	writeLineuparrJSON(w, 202, initialResponse)
	return false
}

// This cheap check distinguishes a stale proof from an unavailable capture
// without projecting review cards or running either matcher.
func (s *dispatcharrServer) currentImpactCaptureAvailable() bool {
	inputs := s.lineup.reviewInputsRevision()
	conn, connected := s.config.Get()
	s.reviewMu.RLock()
	snapshot := s.snapshot
	s.reviewMu.RUnlock()
	return connected && snapshot.reviewSources != nil && snapshot.reviewInputs != nil &&
		s.automaticImpactSnapshotCurrent(snapshot, inputs, inputs.config, conn)
}

func (s *dispatcharrServer) automaticImpactSnapshotCurrent(snapshot dispatcharrMatchSnapshot, inputs reviewInputsRevision, config appconfig.Config, conn dispatcharr.Config) bool {
	return inputs.config == config && supplementalEvidenceCurrent(snapshot, inputs) && snapshot.warning == "" && !snapshot.fetchedAt.IsZero() && snapshot.dispatcharrFingerprint == conn.Fingerprint() && snapshot.lineupFingerprint == config.Fingerprint() && snapshot.guide == s.lineup.state.GetForSource(config.Fingerprint()) && !s.inventoryDrift(snapshot)
}

func (s *dispatcharrServer) buildCapturedImpactDraft(w http.ResponseWriter, r *http.Request, snapshot dispatcharrMatchSnapshot, config appconfig.Config, inputs reviewInputsRevision, state string) (*builder.Draft, bool) {
	return s.buildCapturedChoiceDraft(w, r, snapshot, config, inputs, state, s.lineup.automaticProjection)
}

// A missing-warning proof uses channel identity and inclusion, not the
// automatic export projection. Passing nil keeps that work off the save path.
func (s *dispatcharrServer) buildCapturedChoiceDraft(w http.ResponseWriter, r *http.Request, snapshot dispatcharrMatchSnapshot, config appconfig.Config, inputs reviewInputsRevision, state string, project func(*builder.Draft, appconfig.Config)) (*builder.Draft, bool) {
	s.lineup.draftMu.Lock()
	defer s.lineup.draftMu.Unlock()
	draft, err := s.lineup.builder.BuildCaptured(r.Context(), builder.LineupContext{SourceFingerprint: config.Fingerprint(), Country: config.Gracenote.Country, PostalCode: config.Gracenote.PostalCode, ProviderName: config.Gracenote.ProviderName, LineupID: config.Gracenote.LineupID}, copyReviewInputs(snapshot.reviewInputs), snapshot.reviewSources)
	if err != nil {
		http.Error(w, "Unable to prepare captured review: "+err.Error(), 500)
		return nil, false
	}
	if inputs != s.lineup.reviewInputsRevision() || state != s.lineup.builder.ReviewStateToken() {
		http.Error(w, "Review changed while preparing captured inputs", 409)
		return nil, false
	}
	draft.SourceFingerprint = config.Fingerprint()
	draft.ResetGeneration = s.lineup.builder.ResetGeneration()
	draft.PublicationGeneration = s.lineup.builder.PublicationGeneration()
	if project != nil {
		project(draft, config)
		if inputs != s.lineup.reviewInputsRevision() || state != s.lineup.builder.ReviewStateToken() {
			http.Error(w, "Review changed while projecting captured inputs", 409)
			return nil, false
		}
		draft.AutomaticLease.StateToken = state
		draft.AutomaticLease.GuideToken = fmt.Sprintf("%p", inputs.guide)
	}
	return draft, true
}

func compareSupplementalImpact(draft *builder.Draft, inventory []dispatcharr.IdentityStream, decisions map[string]builder.SupplementalDecision, primary map[string]builder.MatchDecision, result dispatcharr.ImpactResult, connection string) []supplementalImpactRow {
	exported := builder.ExportCustomizedDraft(draft)
	return compareSupplementalImpactExports(draft, inventory, decisions, primary, result, connection, exported, exported)
}

func compareSupplementalImpactExports(draft *builder.Draft, inventory []dispatcharr.IdentityStream, decisions map[string]builder.SupplementalDecision, primary map[string]builder.MatchDecision, result dispatcharr.ImpactResult, connection string, beforeExport, afterExport builder.ExportFile) []supplementalImpactRow {
	// The export's stable per-category ordering retains target IDs internally.
	// Names and serialized numbers are not unique identifiers (005.10 and 5.1
	// serialize alike); never join or overwrite results using those display fields.
	before, after := map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, phase := range []struct {
		rows     []dispatcharr.ImpactMatch
		dest     map[string]map[string]bool
		exported builder.ExportFile
	}{{result.Baseline, before, beforeExport}, {result.Proposed, after, afterExport}} {
		for _, r := range phase.rows {
			entries := phase.exported.Categories[r.Category]
			if r.EntryIndex < 0 || r.EntryIndex >= len(entries) {
				continue
			}
			set := map[string]bool{}
			for _, name := range r.Names {
				set[name] = true
			}
			phase.dest[entries[r.EntryIndex].ChannelID] = set
		}
	}
	byLiteral := make(map[string][]dispatcharr.IdentityStream)
	currentCounts := make(map[string]int)
	seenPhysical := make(map[supplementalImpactPhysical]bool)
	physicalInventory := make([]dispatcharr.IdentityStream, 0, len(inventory))
	for _, stream := range inventory {
		key := supplementalLiteral(stream.Name)
		physical := supplementalImpactPhysical{stream.Name, stream.AccountID, stream.ID}
		if seenPhysical[physical] {
			continue
		}
		seenPhysical[physical] = true
		physicalInventory = append(physicalInventory, stream)
		byLiteral[key] = append(byLiteral[key], stream)
		currentCounts[key]++
	}
	rows := []supplementalImpactRow{}
	for _, c := range draft.Channels {
		if !c.Included {
			continue
		}
		selectedFingerprints := map[string]bool{}
		selectedCounts := map[string]int{}
		selectedNames := map[string]bool{}
		confirmedNames := map[string]bool{}
		deniedNames := map[string]bool{}
		saved := []builder.SupplementalDecision{}
		for _, d := range decisions {
			if d.ChannelID == c.ID && d.StationID == c.StationID && d.PlacementID == c.PlacementID && d.RawCallSign == c.CallSign && d.DispatcharrFingerprint == connection {
				saved = append(saved, d)
				key := supplementalLiteral(d.StreamName)
				switch d.Decision {
				case "confirmed":
					selectedFingerprints[key+"\x00"+d.StreamFingerprint] = true
					selectedCounts[key]++
					selectedNames[key] = true
					confirmedNames[key] = true
				case "denied":
					deniedNames[key] = true
				}
			}
		}
		row := supplementalImpactRow{ChannelID: c.ID, ChannelName: c.Name, ChannelNumber: c.Number, Selected: []supplementalImpactPhysical{}, Matched: []supplementalImpactPhysical{}, Extra: []supplementalImpactPhysical{}, Missed: []supplementalImpactPhysical{}, ProtectedConflicts: []string{}, SameNameConflicts: []string{}}
		baseline, proposed := before[c.ID], after[c.ID]
		row.NoMatch = len(proposed) == 0
		proposedLiterals := make(map[string]bool, len(proposed))
		for name := range proposed {
			proposedLiterals[supplementalLiteral(name)] = true
		}
		allMatched := func(key string) bool {
			for _, stream := range byLiteral[key] {
				if !proposed[stream.Name] {
					return false
				}
			}
			return true
		}
		recheck := map[string]bool{}
		supplementalDenies := map[string]bool{}
		for _, d := range saved {
			key := supplementalLiteral(d.StreamName)
			switch d.Decision {
			case "confirmed":
				physical := supplementalImpactPhysical{d.StreamName, d.M3UAccountID, d.StreamID}
				row.Selected = append(row.Selected, physical)
				if len(byLiteral[key]) == 0 {
					row.Unavailable = appendUniqueReviewString(row.Unavailable, d.StreamName)
				} else if !allMatched(key) {
					row.Missed = append(row.Missed, physical)
					recheck[key] = true
				}
			case "denied":
				supplementalDenies[d.StreamName] = true
			}
		}
		primaryCoveredPhysical := map[string]bool{}
		primaryCoveredNames := map[string]bool{}
		scopedPrimary := []builder.MatchDecision{}
		for _, d := range primary {
			// An unknown or other-connection record cannot contest a current
			// placement or authorize replacing active history for this capture.
			if d.ChannelID != c.ID || d.DispatcharrFingerprint != connection {
				continue
			}
			scopedPrimary = append(scopedPrimary, d)
			key := supplementalLiteral(d.StreamName)
			primaryCoveredPhysical[d.StreamFingerprint] = true
			primaryCoveredNames[key] = true
			switch d.Decision {
			case "confirmed":
				confirmedNames[key] = true
			case "denied":
				deniedNames[key] = true
			}
		}
		// Exact historical members consume slots first. Remaining slots may be
		// occupied by replacement IDs with the same name; no provenance is
		// rewritten. Additional same-name members remain visible as expansion.
		replacementSlots := map[string]int{}
		unmatchedCounts := map[string]int{}
		for name, count := range selectedCounts {
			replacementSlots[name] = count
		}
		for _, stream := range physicalInventory {
			literal := supplementalLiteral(stream.Name)
			if selectedFingerprints[literal+"\x00"+stream.Fingerprint] && replacementSlots[literal] > 0 {
				replacementSlots[literal]--
			} else {
				unmatchedCounts[literal]++
			}
		}
		for _, stream := range physicalInventory {
			physical := supplementalImpactPhysical{stream.Name, stream.AccountID, stream.ID}
			literal := supplementalLiteral(stream.Name)
			selectedMember := selectedFingerprints[literal+"\x00"+stream.Fingerprint] && selectedNames[literal]
			if !selectedMember && replacementSlots[literal] > 0 {
				selectedMember = true
				// If multiple candidates compete for fewer missing historical
				// members, no physical replacement can be identified honestly.
				// Report the name-level ambiguity instead of arbitrary extras.
				if unmatchedCounts[literal] <= replacementSlots[literal] {
					replacementSlots[literal]--
					unmatchedCounts[literal]--
				}
			}
			if proposed[stream.Name] {
				row.Matched = append(row.Matched, physical)
				coveredByPrimary := primaryCoveredPhysical[stream.Fingerprint] || primaryCoveredNames[literal]
				if !selectedMember && !coveredByPrimary && !baseline[stream.Name] {
					row.Extra = append(row.Extra, physical)
				}
			}
			if selectedNames[literal] && currentCounts[literal] > selectedCounts[literal] {
				row.SameNameConflicts = appendUniqueReviewString(row.SameNameConflicts, stream.Name+" expands across unselected physical streams/accounts")
				recheck[literal] = true
			}
			if confirmedNames[literal] && deniedNames[literal] {
				row.SameNameConflicts = appendUniqueReviewString(row.SameNameConflicts, stream.Name+" has opposing saved outcomes; current schema cannot represent them")
				recheck[literal] = true
			}
		}
		for name := range baseline {
			key := supplementalLiteral(name)
			if !proposed[name] && !(deniedNames[key] && !confirmedNames[key] && !proposedLiterals[key]) {
				row.ProtectedConflicts = append(row.ProtectedConflicts, "Previously matched name lost: "+name)
				recheck[key] = true
			}
		}
		for name := range supplementalDenies {
			key := supplementalLiteral(name)
			if proposedLiterals[key] && !confirmedNames[key] {
				row.ProtectedConflicts = appendUniqueReviewString(row.ProtectedConflicts, "Saved supplemental denial still matches: "+name)
				recheck[key] = true
			}
		}
		for _, d := range scopedPrimary {
			key := supplementalLiteral(d.StreamName)
			if d.Decision == "confirmed" {
				if len(byLiteral[key]) == 0 {
					row.Unavailable = appendUniqueReviewString(row.Unavailable, d.StreamName)
				} else if !allMatched(key) {
					row.ProtectedConflicts = appendUniqueReviewString(row.ProtectedConflicts, "Saved primary confirmation is missing: "+d.StreamName)
					recheck[key] = true
				}
			}
			if d.Decision == "denied" && proposedLiterals[key] {
				row.ProtectedConflicts = appendUniqueReviewString(row.ProtectedConflicts, "Saved primary denial still matches: "+d.StreamName)
				recheck[key] = true
			}
		}
		physicalRechecks := map[supplementalImpactPhysical]bool{}
		for key := range recheck {
			for _, stream := range byLiteral[key] {
				p := supplementalImpactPhysical{stream.Name, stream.AccountID, stream.ID}
				if !physicalRechecks[p] {
					physicalRechecks[p] = true
					row.Recheck = append(row.Recheck, p)
				}
			}
		}
		sort.Slice(row.Recheck, func(i, j int) bool {
			a, b := row.Recheck[i], row.Recheck[j]
			if a.Name != b.Name {
				return a.Name < b.Name
			}
			if a.AccountID != b.AccountID {
				return a.AccountID < b.AccountID
			}
			return a.StreamID < b.StreamID
		})
		sort.Strings(row.Unavailable)
		sort.Strings(row.ProtectedConflicts)
		sort.Strings(row.SameNameConflicts)
		// Consumers share aliases between targets. Keep collateral findings
		// even when this target has no saved supplemental decision of its own.
		if row.NoMatch || len(saved) > 0 || len(row.Extra) > 0 || len(row.ProtectedConflicts) > 0 || len(row.Unavailable) > 0 || len(row.SameNameConflicts) > 0 {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ChannelID < rows[j].ChannelID })
	return rows
}
