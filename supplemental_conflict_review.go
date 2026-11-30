package main

import (
	"strings"

	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

const impactConflictEvidence = "consumer-conflict:"

func conflictEvidence(d builder.SupplementalDecision) string {
	for _, ref := range d.EvidenceRefs {
		if strings.HasPrefix(ref, impactConflictEvidence) {
			return strings.TrimPrefix(ref, impactConflictEvidence)
		}
	}
	return ""
}

// The only proof eligible for replacing an active choice is the still-current
// validation that generated this immutable offer.
func (s *dispatcharrServer) conflictReviewState(fingerprint string) (string, string, bool) {
	s.impactMu.Lock()
	job := s.impactCompleted
	if job == nil {
		job = s.impact
	}
	valid := job != nil && job.response.State == "complete" && job.response.Fingerprint == fingerprint
	s.impactMu.Unlock()
	if !valid || !s.impactCurrent(job) {
		return "", "", false
	}
	return job.state, job.exportNameToken, true
}

func (s *dispatcharrServer) appendConflictGroups(ordinary []supplementalGroup, draft *builder.Draft, snapshot dispatcharrMatchSnapshot, source string) []supplementalGroup {
	s.impactMu.Lock()
	job := s.impactCompleted
	if job == nil {
		job = s.impact
	}
	if job == nil || job.response.State != "complete" || job.snapshot != snapshotIdentity(snapshot) {
		s.impactMu.Unlock()
		return ordinary
	}
	rows, fingerprint := job.response.Rows, job.response.Fingerprint
	s.impactMu.Unlock()
	if _, _, current := s.conflictReviewState(fingerprint); !current {
		return ordinary
	}
	hasConflicts := false
	for _, row := range rows {
		if len(row.Recheck) != 0 {
			hasConflicts = true
			break
		}
	}
	if !hasConflicts {
		return ordinary
	}

	type physical struct {
		account, id int64
		name        string
	}
	inventory := make(map[physical]dispatcharr.IdentityStream, len(snapshot.identityStreams))
	for _, stream := range snapshot.identityStreams {
		inventory[physical{stream.AccountID, stream.ID, stream.Name}] = stream
	}
	targets := map[string]builder.DraftChannel{}
	for _, c := range draft.Channels {
		if c.Included {
			targets[c.ID] = c
		}
	}
	decisions := []builder.SupplementalDecision{}
	seen := map[string]bool{}
	for _, row := range rows {
		target, ok := targets[row.ChannelID]
		if !ok {
			continue
		}
		for _, pick := range row.Recheck {
			stream, ok := inventory[physical{pick.AccountID, pick.StreamID, pick.Name}]
			if !ok {
				continue
			}
			c := dispatcharr.SupplementalCandidate{
				Target: dispatcharr.SupplementalTarget{ID: target.ID, StationID: target.StationID, PlacementID: target.PlacementID, Number: target.Number, Name: target.Name, CallSign: target.CallSign},
				Stream: stream, Rank: 4, Reason: "Validation found a conflict for this stream; choose again.", Evidence: impactConflictEvidence + fingerprint,
			}
			d := supplementalDecision(c, source, snapshot.dispatcharrFingerprint, job.snapshot)
			if !seen[d.Key] {
				seen[d.Key] = true
				decisions = append(decisions, d)
			}
		}
	}
	conflicts := supplementalGroups(decisions, false)
	if len(conflicts) == 0 {
		return ordinary
	}
	type literalTarget struct{ channel, name string }
	affected := map[literalTarget]bool{}
	for i := range conflicts {
		g := &conflicts[i]
		// An old normal-review card (or an older conflict report) must not
		// acquire permission to replace choices on this new conflict proof.
		g.Key = "supp:conflict:" + supplementalHash([]string{g.Key, fingerprint})
		for i := range g.Constituents {
			g.Constituents[i].GroupKey = g.Key
		}
		g.NeedsReview = true
		g.ReviewWarning = "This stream conflicts with the export check. Confirm or Deny again to replace the prior choice for this exact name."
		affected[literalTarget{g.ChannelID, supplementalLiteral(g.Alias)}] = true
	}
	for _, group := range ordinary {
		if !affected[literalTarget{group.ChannelID, supplementalLiteral(group.Alias)}] {
			conflicts = append(conflicts, group)
		}
	}
	return conflicts
}

// refreshMu held by the decision handler; never retire its new receipt when
// the replacement has the same physical key as the archived choice.
func (s *dispatcharrServer) retireReplacedOperations(removed []string, keep string) {
	if len(removed) == 0 {
		return
	}
	keys := make(map[string]bool, len(removed))
	for _, key := range removed {
		keys[key] = true
	}
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	for token, op := range s.operations {
		if token == keep {
			continue
		}
		for _, key := range op.Members {
			if keys[key] {
				op.State = "superseded"
				s.operations[token] = op
				break
			}
		}
	}
}
