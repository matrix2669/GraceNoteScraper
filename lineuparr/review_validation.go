package lineuparr

// WhileReviewValidation keeps all saved state used by an empty review proof
// stable while a worker installs its prepared result.
func (s *Service) WhileReviewValidation(inputs, state, exportNames string, reset uint64, action func() error) error {
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	if s.store.reviewInputTokenLocked() != inputs || s.store.reviewTokenLocked() != state ||
		s.store.exportNameTokenLocked() != exportNames || s.store.state.ResetGeneration != reset {
		return ErrStaleReview
	}
	return action()
}
