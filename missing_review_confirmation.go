package main

import (
	"net/http"
	"sort"

	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

type missingReviewConfirmation struct {
	ChannelID     string `json:"channelId"`
	Name          string `json:"name"`
	Proof         string `json:"proof"`
	ChannelName   string `json:"channelName,omitempty"`
	ChannelNumber string `json:"channelNumber,omitempty"`
}
type missingReviewRecords struct {
	primary      map[string]builder.MatchDecision
	supplemental map[string]builder.SupplementalDecision
}

func (m missingReviewRecords) proof(snapshot, inventory, channel, literal string) string {
	return supplementalHash([]any{snapshot, inventory, channel, literal, m.primary, m.supplemental})
}

// Compare exact raw literals (case/spacing only), not lossy review grouping.
// A same-name replacement on any account is present and must never be removed.
func missingReviewChoices(draft *builder.Draft, snapshot dispatcharrMatchSnapshot, inventory string, primary map[string]builder.MatchDecision, supplemental map[string]builder.SupplementalDecision) []missingReviewConfirmation {
	present := map[string]bool{}
	for _, stream := range snapshot.identityStreams {
		present[supplementalLiteral(stream.Name)] = true
	}
	channels := map[string]builder.DraftChannel{}
	for _, channel := range draft.Channels {
		if channel.Included {
			channels[channel.ID] = channel
		}
	}
	type scope struct{ channel, literal string }
	records := map[scope]missingReviewRecords{}
	names := map[scope]string{}
	add := func(channel, name, decision, connection string) (scope, missingReviewRecords, bool) {
		k := scope{channel, supplementalLiteral(name)}
		if _, ok := channels[channel]; !ok || decision != "confirmed" || connection != snapshot.dispatcharrFingerprint || k.literal == "" || present[k.literal] {
			return k, missingReviewRecords{}, false
		}
		r, ok := records[k]
		if !ok {
			r = missingReviewRecords{map[string]builder.MatchDecision{}, map[string]builder.SupplementalDecision{}}
			records[k] = r
		}
		if names[k] == "" || name < names[k] {
			names[k] = name
		}
		return k, r, true
	}
	for key, row := range primary {
		if _, r, ok := add(row.ChannelID, row.StreamName, row.Decision, row.DispatcharrFingerprint); ok {
			r.primary[key] = row
		}
	}
	for key, row := range supplemental {
		c := channels[row.ChannelID]
		if row.StationID != c.StationID || row.PlacementID != c.PlacementID || row.RawCallSign != c.CallSign {
			continue
		}
		if _, r, ok := add(row.ChannelID, row.StreamName, row.Decision, row.DispatcharrFingerprint); ok {
			r.supplemental[key] = row
		}
	}
	result := make([]missingReviewConfirmation, 0, len(records))
	id := snapshotIdentity(snapshot)
	for k, r := range records {
		c := channels[k.channel]
		result = append(result, missingReviewConfirmation{ChannelID: k.channel, ChannelName: reviewDisplayName(c), ChannelNumber: c.Number, Name: names[k], Proof: r.proof(id, inventory, k.channel, k.literal)})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].ChannelID != result[j].ChannelID {
			return result[i].ChannelID < result[j].ChannelID
		}
		return result[i].Name < result[j].Name
	})
	return result
}

func (s *dispatcharrServer) removeMissingReviewChoice(w http.ResponseWriter, r *http.Request, missing missingReviewConfirmation) {
	literal := supplementalLiteral(missing.Name)
	if missing.ChannelID == "" || literal == "" || missing.Proof == "" {
		http.Error(w, "A current missing confirmation is required", 400)
		return
	}
	conn, connected := s.config.Get()
	cfg, configured, _ := s.lineup.store.Get()
	inputs := s.lineup.reviewInputsRevision()
	state := s.lineup.builder.ReviewStateToken()
	inventory := s.inventoryObservationToken()
	s.reviewMu.RLock()
	snapshot := s.snapshot
	s.reviewMu.RUnlock()
	id := snapshotIdentity(snapshot)
	if !connected || !configured || snapshot.reviewSources == nil || !s.automaticImpactSnapshotCurrent(snapshot, inputs, cfg, conn) {
		http.Error(w, "The captured inventory changed. Refresh streams before removing a warning.", 409)
		return
	}
	// Use the same captured draft and absence logic as the warning. Neither a
	// provider request nor a fresh matching pass is needed to remove it.
	draft, ok := s.buildCapturedChoiceDraft(w, r, snapshot, cfg, inputs, state, nil)
	if !ok {
		return
	}
	primary := s.lineup.builder.MatchDecisions(cfg.Fingerprint())
	supplemental := s.lineup.builder.SupplementalDecisions(cfg.Fingerprint())
	proven := false
	for _, item := range missingReviewChoices(draft, snapshot, inventory, primary, supplemental) {
		if item.ChannelID == missing.ChannelID && supplementalLiteral(item.Name) == literal && item.Proof == missing.Proof {
			proven = true
			break
		}
	}
	if !proven {
		http.Error(w, "This missing confirmation changed. Reload review before removing it.", 409)
		return
	}
	var primaryKeys, supplementalKeys []string
	for key, row := range primary {
		if row.ChannelID == missing.ChannelID && row.Decision == "confirmed" && row.DispatcharrFingerprint == conn.Fingerprint() && supplementalLiteral(row.StreamName) == literal {
			primaryKeys = append(primaryKeys, key)
		}
	}
	var target builder.DraftChannel
	for _, c := range draft.Channels {
		if c.ID == missing.ChannelID {
			target = c
			break
		}
	}
	for key, row := range supplemental {
		if row.ChannelID == missing.ChannelID && row.Decision == "confirmed" && row.DispatcharrFingerprint == conn.Fingerprint() && supplementalLiteral(row.StreamName) == literal && row.StationID == target.StationID && row.PlacementID == target.PlacementID && row.RawCallSign == target.CallSign {
			supplementalKeys = append(supplementalKeys, key)
		}
	}
	if !s.saveWhileCurrent(conn, cfg, func() error {
		return s.commitAdmittedDecision(reviewAdmission{inputs: inputs}, func() error {
			return s.lineup.builder.ClearExactReviewChoices(cfg.Fingerprint(), state, primaryKeys, supplementalKeys, func(write func() error) error {
				if r.Context().Err() != nil {
					return builder.ErrStaleReview
				}
				return s.whileAdmissionSnapshot(reviewAdmission{snapshot: id, inventory: inventory}, write)
			})
		})
	}, w) {
		return
	}
	s.retireDecisionOperations(append(primaryKeys, supplementalKeys...))
	s.deferImpactAfterUndo()
	writeLineuparrJSON(w, 200, map[string]bool{"saved": true})
}
