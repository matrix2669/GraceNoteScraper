package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/daniel-widrick/GraceNoteScraper/appconfig"
	"github.com/daniel-widrick/GraceNoteScraper/guide"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
	"github.com/daniel-widrick/GraceNoteScraper/lineupindex"
	"net/http"
	"time"
)

type reviewInputsRevision struct {
	config      appconfig.Config
	guide       *guide.TVGuide
	index, tmdb uint64
	choices     string
	policy      string
}
type preparedReviewInputs struct {
	key     reviewInputsRevision
	inputs  []builder.InputChannel
	sources []builder.SourceStatus
}
type cachedReviewDraft struct {
	key       string
	inputsKey reviewInputsRevision
	data      []byte
	lease     *builder.AutomaticMatchLease
	inputs    []builder.InputChannel
	builtAt   time.Time
	sources   *builder.SourceCapture
}

func (s *lineuparrServer) reviewInputsRevision() reviewInputsRevision {
	config, _, _ := s.store.Get()
	key := reviewInputsRevision{policy: lineupindex.ActiveEvidencePolicy + "/" + lineupindex.EvidenceQuarantinePolicy + "/" + lineupindex.EvidenceAdjudicationPolicy, config: config, guide: s.state.GetForSource(config.Fingerprint()), choices: s.builder.ReviewInputToken()}
	if s.marketIndex != nil {
		key.index = s.marketIndex.EvidenceRevision()
	}
	if s.tmdbEvidenceRevision != nil {
		key.tmdb = s.tmdbEvidenceRevision()
	}
	return key
}
func (s *lineuparrServer) reusableEvidence() bool {
	config, _, _ := s.store.Get()
	return s.builder.LocalReviewSources(config.Gracenote.Country, config.Gracenote.ProviderName) && (s.tmdbCachedEvidence == nil || s.tmdbEvidenceRevision != nil && s.tmdbWhileEvidence != nil)
}

// JSON copies preserve the complete exported input model, including typed
// evidence. No caller may mutate an immutable preparation kept for later reads.
func copyReviewInputs(inputs []builder.InputChannel) []builder.InputChannel {
	data, _ := json.Marshal(inputs)
	var copy []builder.InputChannel
	_ = json.Unmarshal(data, &copy)
	return copy
}
func (s *lineuparrServer) preparedInputs(w http.ResponseWriter) (appconfig.Config, []builder.InputChannel, []builder.SourceStatus, bool) {
	s.preparationMu.Lock()
	defer s.preparationMu.Unlock()
	if !s.capturePlacementCollisions(w) {
		return appconfig.Config{}, nil, nil, false
	}
	key := s.reviewInputsRevision()
	if s.reusableEvidence() && key.guide != nil && key == s.preparation.key {
		return key.config, copyReviewInputs(s.preparation.inputs), copyReviewSources(s.preparation.sources), true
	}
	config, inputs, ok := s.activeInputs(w)
	if !ok {
		return config, nil, nil, false
	}
	sources := s.attachEditorNameEvidence(config, inputs)
	if key != s.reviewInputsRevision() {
		http.Error(w, "Review evidence changed; reload the draft", 409)
		return config, nil, nil, false
	}
	if s.reusableEvidence() {
		s.preparation = preparedReviewInputs{key, copyReviewInputs(inputs), copyReviewSources(sources)}
	}
	return config, inputs, sources, true
}

// Coalesce on-demand readers. Saves never take this mutex or wait for a draft.
// Revisions are checked again before publication; a superseded computation is
// discarded. Optional remote catalogs retain their existing uncached read path.
// Only internal eligibility reads install this request-local captured draft reader.
type capturedReviewDraftKey struct{}
type capturedReviewDraft func(http.ResponseWriter, *http.Request) (*builder.Draft, appconfig.Config, []builder.InputChannel, bool)

func (s *lineuparrServer) buildDraft(w http.ResponseWriter, r *http.Request) (*builder.Draft, appconfig.Config, []builder.InputChannel, bool) {
	if read, ok := r.Context().Value(capturedReviewDraftKey{}).(capturedReviewDraft); ok {
		return read(w, r)
	}

	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	if !s.capturePlacementCollisions(w) {
		return nil, appconfig.Config{}, nil, false
	}
	inputsKey := s.reviewInputsRevision()
	revision := s.builder.ReviewStateToken()
	if s.derivedRevision != nil {
		revision += s.derivedRevision()
	}

	reusable := s.reusableEvidence() && (s.automaticProjection == nil || s.derivedRevision != nil)
	if reusable && s.draftCache.key == revision && s.draftCache.inputsKey == inputsKey && s.draftCache.data != nil && time.Since(s.draftCache.builtAt) < 5*time.Second {
		var draft builder.Draft
		_ = json.Unmarshal(s.draftCache.data, &draft)
		draft.SourceCapture = s.draftCache.sources
		if s.draftCache.lease != nil {
			lease := *s.draftCache.lease
			draft.AutomaticLease = &lease
		}
		if inputsKey != s.reviewInputsRevision() || revision != s.draftRevision() {
			http.Error(w, "Review changed while reading; reload the draft", 409)
			return nil, inputsKey.config, nil, false
		}
		if err := s.builder.ProjectCustomNames(&draft, inputsKey.config.Fingerprint()); err != nil {
			http.Error(w, "Unable to prepare custom lineup names", 500)
			return nil, inputsKey.config, nil, false
		}
		return &draft, inputsKey.config, copyReviewInputs(s.draftCache.inputs), true
	}
	draft, config, inputs, ok := s.buildDraftUncached(w, r)
	if !ok {
		return draft, config, inputs, false
	}
	if inputsKey != s.reviewInputsRevision() {
		http.Error(w, "Review evidence changed; reload the draft", 409)
		return nil, config, nil, false
	}
	current := s.builder.ReviewStateToken()
	if s.derivedRevision != nil {
		current += s.derivedRevision()
	}
	if current != revision {
		http.Error(w, "Review changed while building; reload the draft", 409)
		return nil, config, nil, false
	}
	if reusable {
		data, err := json.Marshal(draft)
		if err == nil {
			s.draftCache = cachedReviewDraft{key: revision, inputsKey: inputsKey, data: data, lease: draft.AutomaticLease, inputs: copyReviewInputs(inputs), builtAt: time.Now(), sources: draft.SourceCapture}
		}
	}
	if err := s.builder.ProjectCustomNames(draft, config.Fingerprint()); err != nil {
		http.Error(w, "Unable to prepare custom lineup names", 500)
		return nil, config, nil, false
	}
	return draft, config, inputs, true
}

func configurationToken(config appconfig.Config) string {
	data, _ := json.Marshal(config)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
func (s *lineuparrServer) draftRevision() string {
	revision := s.builder.ReviewStateToken()
	if s.derivedRevision != nil {
		revision += s.derivedRevision()
	}
	return revision
}
func (s *lineuparrServer) whileEvidence(index, tmdb uint64, action func() error) error {
	retained := func() error {
		if s.tmdbWhileEvidence == nil {
			return action()
		}
		current, err := s.tmdbWhileEvidence(tmdb, action)
		if err != nil {
			return err
		}
		if !current {
			return builder.ErrStaleReview
		}
		return nil
	}
	if s.marketIndex == nil {
		return retained()
	}
	current, err := s.marketIndex.WhileEvidenceRevision(index, retained)
	if err != nil {
		return err
	}
	if !current {
		return builder.ErrStaleReview
	}
	return nil
}

func copyReviewSources(sources []builder.SourceStatus) []builder.SourceStatus {
	data, _ := json.Marshal(sources)
	var result []builder.SourceStatus
	_ = json.Unmarshal(data, &result)
	return result
}

// Register derived placement holds before taking the existing evidence tokens.
func (s *lineuparrServer) capturePlacementCollisions(w http.ResponseWriter) bool {
	cfg, configured, _ := s.store.Get()
	if !configured {
		return true
	}
	g := s.state.GetForSource(cfg.Fingerprint())
	if g == nil {
		return true
	}
	rows := g.LineupChannels
	if len(rows) == 0 {
		rows = g.Channels
	}
	inputs := make([]builder.InputChannel, 0, len(rows))
	for _, c := range rows {
		inputs = append(inputs, lineupInput(c))
	}
	if err := s.builder.StabilizePlacementKeys(cfg.Fingerprint(), inputs); err != nil {
		http.Error(w, "Unable to save ambiguous LineupARR placement keys", http.StatusInternalServerError)
		return false
	}
	return true
}
