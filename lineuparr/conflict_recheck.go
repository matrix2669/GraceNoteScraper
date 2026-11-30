package lineuparr

import (
	"errors"
	"time"
)

// ReplacedReviewChoice is the audit of an explicit conflict decision. Archived
// records neither match streams nor appear as active choices.
type ReplacedReviewChoice struct {
	Operation    string                 `json:"operation"`
	ReplacedAt   time.Time              `json:"replacedAt"`
	Primary      []MatchDecision        `json:"primary,omitempty"`
	Supplemental []SupplementalDecision `json:"supplemental,omitempty"`
}

// The export label token is not part of the scored-review lease. It only
// invalidates exact export validation when a saved override changes.
func (s *StateStore) exportNameTokenLocked() string {
	return stateToken(State{CustomNameState: s.state.CustomNameState})
}

func (s *Service) ExportNameToken() string {
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	return s.store.exportNameTokenLocked()
}

// ReplaceConflictingStreamChoices is exclusively for a current validation
// reoffer. No state is cleared when the finding is discovered or displayed.
func (s *Service) ReplaceConflictingStreamChoices(source, inputToken, proofToken, exportNameToken string, rows []SupplementalDecision, guard func(func() error) error) ([]string, error) {
	if source == "" || proofToken == "" || len(rows) == 0 || guard == nil {
		return nil, errors.New("validated conflict decision and admission required")
	}
	scope := rows[0]
	literal := literalSupplementalName(scope.StreamName)
	if literal == "" || scope.ChannelID == "" || scope.StationID == "" || scope.DispatcharrFingerprint == "" || scope.OperationID == "" || scope.GroupKey == "" || scope.AdmittedSnapshot == "" {
		return nil, errors.New("incomplete conflict decision identity")
	}
	for _, row := range rows {
		if row.Origin != SupplementalOrigin || row.SourceFingerprint != source || row.Key != SupplementalKey(row) || row.ChannelID != scope.ChannelID ||
			row.StationID != scope.StationID || row.PlacementID != scope.PlacementID || row.RawCallSign != scope.RawCallSign ||
			row.DispatcharrFingerprint != scope.DispatcharrFingerprint || row.GroupKey != scope.GroupKey || row.OperationID != scope.OperationID ||
			row.AdmittedSnapshot != scope.AdmittedSnapshot || row.StreamFingerprint == "" || row.RetrievalVersion == "" ||
			literalSupplementalName(row.StreamName) != literal || row.Decision != scope.Decision || (row.Decision != "confirmed" && row.Decision != "denied") {
			return nil, errors.New("mixed or incomplete conflict decision")
		}
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if s.store.reviewInputTokenLocked() != inputToken || s.store.reviewTokenLocked() != proofToken || s.store.exportNameTokenLocked() != exportNameToken ||
		(s.store.state.SourceFingerprint != "" && s.store.state.SourceFingerprint != source) {
		return nil, ErrStaleReview
	}
	if inc := s.store.state.Channels[scope.ChannelID].Included; inc != nil && !*inc {
		return nil, ErrMatchChannelExcluded
	}
	previous := s.store.state
	next := cloneReviewState(previous)
	if next.SourceFingerprint == "" {
		next.SourceFingerprint = source
	}
	archive := ReplacedReviewChoice{Operation: scope.OperationID, ReplacedAt: time.Now().UTC()}
	removed := []string{}
	for key, d := range previous.MatchDecisions {
		if d.ChannelID == scope.ChannelID && d.DispatcharrFingerprint == scope.DispatcharrFingerprint && literalSupplementalName(d.StreamName) == literal {
			archive.Primary = append(archive.Primary, d)
			removed = append(removed, key)
			delete(next.MatchDecisions, key)
		}
	}
	for key, d := range previous.SupplementalDecisions {
		if d.SourceFingerprint == source && d.DispatcharrFingerprint == scope.DispatcharrFingerprint &&
			d.ChannelID == scope.ChannelID && d.StationID == scope.StationID && d.PlacementID == scope.PlacementID &&
			d.RawCallSign == scope.RawCallSign && literalSupplementalName(d.StreamName) == literal {
			archive.Supplemental = append(archive.Supplemental, d)
			removed = append(removed, key)
			delete(next.SupplementalDecisions, key)
		}
	}
	if len(removed) != 0 {
		next.ReplacedReviewChoices = append(append([]ReplacedReviewChoice(nil), previous.ReplacedReviewChoices...), archive)
	}
	for _, row := range rows {
		if _, belongsToOtherScope := next.SupplementalDecisions[row.Key]; belongsToOtherScope {
			return nil, ErrStaleReview
		}
		row.UpdatedAt = archive.ReplacedAt
		next.SupplementalDecisions[row.Key] = row
	}
	s.store.state = next
	if err := guard(s.store.saveLocked); err != nil {
		s.store.state = previous
		return nil, err
	}
	return removed, nil
}
