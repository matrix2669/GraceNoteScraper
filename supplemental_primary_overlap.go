package main

import (
	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

// A supplemental choice does not become a primary decision just because an
// unchanged literal is later scored. Keep its own history, aliases and Undo;
// remove only the duplicate actionable offer at the same exact current target.
func filterPreviouslyReviewedSupplemental(candidates []dispatcharr.Candidate, draft *builder.Draft, source, connection string, history map[string]builder.SupplementalDecision) []dispatcharr.Candidate {
	if len(candidates) == 0 || len(history) == 0 {
		return candidates
	}
	type nameKey struct{ target, name string }
	targets := make(map[string]builder.DraftChannel, len(draft.Channels))
	for _, target := range draft.Channels {
		if target.Included {
			targets[target.ID] = target
		}
	}
	state := map[nameKey]uint8{}
	for _, saved := range history {
		target, ok := targets[saved.ChannelID]
		if !ok || saved.Origin != builder.SupplementalOrigin || saved.SourceFingerprint != source || saved.DispatcharrFingerprint != connection ||
			target.StationID == "" || saved.StationID != target.StationID || saved.PlacementID != target.PlacementID || saved.RawCallSign != target.CallSign {
			continue
		}
		key := nameKey{saved.ChannelID, supplementalLiteral(saved.StreamName)}
		if key.name == "" {
			continue
		}
		switch saved.Decision {
		case "confirmed":
			state[key] |= 1
		case "denied":
			state[key] |= 2
		}
	}
	kept := make([]dispatcharr.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		key := nameKey{candidate.ChannelID, supplementalLiteral(candidate.StreamName)}
		choice := state[key]
		// Do not hide unresolved feed warnings or opposing history.
		covered := candidate.ReviewWarning == "" && (choice == 1 || choice == 2)
		if covered && choice == 1 {
			for _, alias := range targets[candidate.ChannelID].SuppressedAliasEvidence {
				if supplementalLiteral(alias.Value) == key.name {
					covered = false
					break
				}
			}
		}
		if !covered {
			kept = append(kept, candidate)
		}
	}
	return kept
}

// The supplemental save holds refreshMu and reviewMu here. Retire any already
// offered scored group containing the now-reviewed literal before another tab
// can save against it. A group may contain other raw names; a current read will
// offer just the remaining members with new admission. Saved receipts survive.
func (s *dispatcharrServer) retireOverlappingPrimaryOffersLocked(rows []builder.SupplementalDecision) {
	type nameKey struct{ target, name string }
	settled := make(map[nameKey]bool, len(rows))
	for _, row := range rows {
		settled[nameKey{row.ChannelID, supplementalLiteral(row.StreamName)}] = true
	}
	for group, members := range s.admission.groups {
		token := s.admission.tokens[group]
		op := s.operations[token]
		if op.State != "offered" {
			continue
		}
		for _, key := range members {
			if candidate, ok := s.admission.candidates[key]; ok && settled[nameKey{candidate.ChannelID, supplementalLiteral(candidate.StreamName)}] {
				op.State = "superseded"
				s.operations[token] = op
				break
			}
		}
	}
}
