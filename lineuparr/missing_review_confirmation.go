package lineuparr

// ClearExactReviewChoices removes only the fenced physical records, never an
// Undo group. A failed inventory check or disk write leaves every choice intact.
func (s *Service) ClearExactReviewChoices(source, state string, primary, supplemental []string, guard func(func() error) error) error {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if s.store.state.SourceFingerprint != source || s.store.reviewTokenLocked() != state || len(primary)+len(supplemental) == 0 {
		return ErrStaleReview
	}
	previous := s.store.state
	s.store.state = cloneReviewState(previous)
	for _, key := range primary {
		delete(s.store.state.MatchDecisions, key)
	}
	for _, key := range supplemental {
		delete(s.store.state.SupplementalDecisions, key)
	}
	if err := guard(s.store.saveLocked); err != nil {
		s.store.state = previous
		return err
	}
	return nil
}
