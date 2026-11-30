package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/daniel-widrick/GraceNoteScraper/appconfig"
	"github.com/daniel-widrick/GraceNoteScraper/channelcategory"
	"github.com/daniel-widrick/GraceNoteScraper/geocode"
	"github.com/daniel-widrick/GraceNoteScraper/guide"
	lineuparrbuilder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
	"github.com/daniel-widrick/GraceNoteScraper/lineupindex"
	"github.com/daniel-widrick/GraceNoteScraper/providersource"
	"github.com/daniel-widrick/GraceNoteScraper/web"
)

//go:embed lineuparr.html assets/google-maps-address-help.png
var lineuparrFS embed.FS

type lineuparrServer struct {
	resetMu              sync.RWMutex
	preparationMu        sync.Mutex
	preparation          preparedReviewInputs
	draftMu              sync.Mutex
	customNameMu         sync.Mutex
	draftCache           cachedReviewDraft
	derivedRevision      func() string
	tmdbEvidenceRevision func() uint64
	tmdbWhileEvidence    func(uint64, func() error) (bool, error)
	afterBuilderReset    func()

	automaticProjection func(*lineuparrbuilder.Draft, appconfig.Config)
	commitDraft         func(*lineuparrbuilder.Draft, func() error) (bool, error)
	tmdbConfigured      bool
	tmdbEnriching       func() bool
	beforeMarketScan    func() error
	exportDir           string
	store               *appconfig.Store
	state               *GuideState
	builder             *lineuparrbuilder.Service
	marketIndex         *lineupindex.Service
	addressSearcher     providerAddressSearcher
	aliasQueue          *aliasJobQueue
	addressTester       providerAddressTester
	addressMu           sync.Mutex
	nextAddressTest     time.Time
	tmdbCachedEvidence  func(string, bool, int) ([]int, []string, bool)
}

type providerAddressSearcher interface {
	Search(context.Context, string, string, string) ([]geocode.AddressResult, error)
}

type aliasIndexResponse struct {
	lineupindex.Snapshot
	Queue aliasQueueView `json:"queue"`
}

type providerAddressConfigResponse struct {
	Fingerprint    string                        `json:"fingerprint"`
	Address        *lineupindex.ProviderAddress  `json:"address,omitempty"`
	Required       bool                          `json:"required"`
	Enabled        bool                          `json:"enabled"`
	ProviderID     string                        `json:"providerId,omitempty"`
	ProviderLabel  string                        `json:"providerLabel,omitempty"`
	PostalCode     string                        `json:"postalCode,omitempty"`
	CountryCode    string                        `json:"countryCode,omitempty"`
	AttributionURL string                        `json:"attributionUrl,omitempty"`
	Message        string                        `json:"message,omitempty"`
	Checks         []providersource.AddressCheck `json:"checks,omitempty"`
	TestedAt       string                        `json:"testedAt,omitempty"`
}

// Include the active provider even if the discovery service omits it. Address
// requirements are a ZIP-wide preflight, not a property of just the active row.
func (s *lineuparrServer) addressProviders(ctx context.Context, config appconfig.Config) ([]string, error) {
	providers := []web.Provider{{Name: config.Gracenote.ProviderName, Location: config.Gracenote.Location}}
	if s.marketIndex != nil {
		lookup, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		found, err := s.marketIndex.ProviderLineups(lookup, config.Gracenote.Country, config.Gracenote.PostalCode, config.Gracenote.Language)
		if err != nil {
			return nil, errors.New("Unable to check provider address requirements. Please retry.")
		}
		providers = append(providers, found...)
	}
	var names []string
	seen := map[string]bool{}
	for _, provider := range providers {
		source, ok := lineuparrbuilder.ProviderGuideSourceForLineup(provider.Name, provider.Location, config.Gracenote.PostalCode)
		if ok && source.LocationMode == "address" && !seen[provider.Name] {
			seen[provider.Name] = true
			names = append(names, provider.Name)
		}
	}
	return names, nil
}

func (s *lineuparrServer) handlePage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/lineuparr" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, configured, _ := s.store.Get(); !configured {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	data, err := lineuparrFS.ReadFile("lineuparr.html")
	if err != nil {
		http.Error(w, "Lineuparr builder page unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}

func (s *lineuparrServer) handleProviderAddressConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost || r.Method == http.MethodDelete {
		s.handleProviderAddressSave(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.store == nil {
		http.Error(w, "Choose a provider at /setup first", http.StatusConflict)
		return
	}
	config, configured, _ := s.store.Get()
	if !configured {
		http.Error(w, "Choose a provider at /setup first", http.StatusConflict)
		return
	}
	response := providerAddressConfigResponse{
		Fingerprint: config.Fingerprint(),
		PostalCode:  config.Gracenote.PostalCode,
		CountryCode: autocompleteCountryCode(config.Gracenote.Country),
	}
	if raw, err := s.store.Address(config.Fingerprint()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	} else if len(raw) > 0 {
		var address savedProviderAddress
		if json.Unmarshal(raw, &address) == nil {
			response.Address = &address.ProviderAddress
			response.Checks = address.Checks
			response.TestedAt = address.TestedAt
		}
	}
	names, err := s.addressProviders(r.Context(), config)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	response.Required = len(names) > 0
	response.ProviderLabel = strings.Join(names, ", ")
	if source, ok := lineuparrbuilder.ProviderGuideSourceForLineup(config.Gracenote.ProviderName, config.Gracenote.Location, config.Gracenote.PostalCode); ok {
		response.ProviderID = source.ID
	}
	if response.Required {
		response.Enabled = true
		response.Message = "Copy the full address from Google Maps, then Save & test. The address is saved privately on this server and removed when you change providers."
	}
	w.Header().Set("Cache-Control", "no-store")
	writeLineuparrJSON(w, http.StatusOK, response)
}

func (s *lineuparrServer) handleProviderAddressSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	if s.addressSearcher == nil {
		http.Error(w, "Address search is disabled", http.StatusServiceUnavailable)
		return
	}
	config, configured, _ := s.store.Get()
	if !configured {
		http.Error(w, "Choose a provider at /setup first", http.StatusConflict)
		return
	}
	names, err := s.addressProviders(r.Context(), config)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if len(names) == 0 {
		http.Error(w, "No provider source in this ZIP requires a street address", http.StatusConflict)
		return
	}
	var body struct {
		Query string `json:"query"`
	}
	if !decodeLineuparrRequest(w, r, &body) {
		return
	}
	body.Query = strings.TrimSpace(body.Query)
	if len(body.Query) < 5 {
		http.Error(w, "Enter a complete street address", http.StatusBadRequest)
		return
	}
	searchContext, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	results, err := s.addressSearcher.Search(searchContext, body.Query, config.Gracenote.PostalCode, autocompleteCountryCode(config.Gracenote.Country))
	if err != nil {
		http.Error(w, "Unable to search addresses: "+err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeLineuparrJSON(w, http.StatusOK, map[string]any{"results": results})
}

func autocompleteCountryCode(country string) string {
	switch strings.ToUpper(strings.TrimSpace(country)) {
	case "USA":
		return "us"
	case "CAN":
		return "ca"
	case "GBR":
		return "gb"
	case "AUS":
		return "au"
	default:
		return ""
	}
}

func (s *lineuparrServer) handleProviderAddressSave(w http.ResponseWriter, r *http.Request) {
	if !s.addressMu.TryLock() {
		http.Error(w, "An address operation is in progress; please wait and retry.", http.StatusConflict)
		return
	}
	defer s.addressMu.Unlock()
	if s.store == nil {
		http.Error(w, "Choose a provider first", http.StatusConflict)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	var body struct {
		Fingerprint string                      `json:"fingerprint"`
		Address     lineupindex.ProviderAddress `json:"address"`
		AddressText string                      `json:"addressText"`
	}
	if !decodeLineuparrRequest(w, r, &body) {
		return
	}
	config, configured, _ := s.store.Get()
	if !configured || body.Fingerprint != config.Fingerprint() {
		http.Error(w, "Provider changed; reload the page", http.StatusConflict)
		return
	}
	if r.Method != http.MethodDelete && body.AddressText != "" {
		s.testPastedAddress(w, r, body.Fingerprint, body.AddressText)
		return
	}
	var raw json.RawMessage
	if r.Method != http.MethodDelete {
		address, err := validateEphemeralProviderAddress(body.Address, config.Gracenote.PostalCode)
		if err != nil || address.FormattedAddress == "" || address.StreetAddress == "" || !strings.EqualFold(address.CountryCode, autocompleteCountryCode(config.Gracenote.Country)) {
			http.Error(w, "Select a complete address in the configured country and ZIP", http.StatusBadRequest)
			return
		}
		raw, _ = json.Marshal(address)
	}
	if err := s.store.SaveAddress(body.Fingerprint, raw); err != nil {
		http.Error(w, "Unable to save service address; reload and retry", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeLineuparrJSON(w, http.StatusOK, map[string]bool{"saved": len(raw) > 0})
}

func (s *lineuparrServer) handleDraft(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	draft, _, _, ok := s.buildDraft(w, r)
	if !ok {
		return
	}
	writeLineuparrJSON(w, http.StatusOK, draft)
}

func (s *lineuparrServer) handleChannel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	type requestBody struct {
		ChannelID         string `json:"channelId"`
		SourceFingerprint string `json:"sourceFingerprint,omitempty"`
		lineuparrbuilder.ChannelUpdate
	}
	var body requestBody
	if !decodeLineuparrRequest(w, r, &body) {
		return
	}
	body.ChannelID = strings.TrimSpace(body.ChannelID)
	var originalGuide *guide.TVGuide
	if body.CustomName != nil {
		s.customNameMu.Lock()
		defer s.customNameMu.Unlock()
		originalGuide = s.state.Get()
	}
	config, inputs, ok := s.activeInputs(w)
	if !ok {
		return
	}
	if body.CustomName != nil && body.SourceFingerprint != config.Fingerprint() {
		http.Error(w, "The active provider changed; reload the builder before saving", http.StatusConflict)
		return
	}
	known := false
	for _, input := range inputs {
		if input.Key == body.ChannelID {
			known = true
			break
		}
	}
	if !known {
		http.Error(w, "channel does not belong to the active lineup", http.StatusNotFound)
		return
	}
	if body.Category != nil || body.CustomName != nil {
		draft, draftConfig, _, ready := s.buildDraft(w, r)
		if !ready {
			return
		}
		if draftConfig.Fingerprint() != config.Fingerprint() {
			http.Error(w, "The active provider changed; reload the builder before saving", http.StatusConflict)
			return
		}
		if body.CustomName != nil {
			channel := builderChannelIdentity(draft, body.ChannelID)
			if body.CustomNameIdentity == nil || channel.ID == "" || channel.NameIdentity() != *body.CustomNameIdentity {
				http.Error(w, "The channel placement changed; reload the builder before renaming", http.StatusConflict)
				return
			}
			if err := lineuparrbuilder.ValidateCustomChannelName(draft, body.ChannelID, *body.CustomName); err != nil {
				http.Error(w, "Unable to save channel name: "+err.Error(), http.StatusBadRequest)
				return
			}
		}
		if body.Category != nil {
			for _, channel := range draft.Channels {
				if channel.ID == body.ChannelID {
					body.Review = lineuparrbuilder.ReviewCategory(channel, *body.Category)
					break
				}
			}
		}
	}
	placementChanged := false
	current, err := s.store.WhileCurrent(config.Fingerprint(), func() error {
		if body.CustomName != nil {
			s.state.mu.RLock()
			defer s.state.mu.RUnlock()
			if originalGuide == nil || s.state.guide != originalGuide || s.state.sourceFingerprint != config.Fingerprint() {
				placementChanged = true
				return nil
			}
		}
		return s.builder.UpdateChannel(config.Fingerprint(), body.ChannelID, body.ChannelUpdate)
	})
	if placementChanged {
		http.Error(w, "The channel placement changed; reload the builder before renaming", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "Unable to save channel choice: "+err.Error(), http.StatusBadRequest)
		return
	}
	if !current {
		http.Error(w, "The active provider changed; reload the builder before saving", http.StatusConflict)
		return
	}
	result := map[string]any{"saved": true, "categoryReview": body.Review}
	if body.CustomName != nil {
		result["customName"] = strings.TrimSpace(*body.CustomName)
	}
	writeLineuparrJSON(w, http.StatusOK, result)
}

func (s *lineuparrServer) handleCategories(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	var body struct {
		ChannelIDs []string `json:"channelIds"`
		Category   string   `json:"category"`
	}
	if !decodeLineuparrRequest(w, r, &body) {
		return
	}
	if len(body.ChannelIDs) == 0 {
		http.Error(w, "select at least one channel", http.StatusBadRequest)
		return
	}
	if len(body.ChannelIDs) > 1000 {
		http.Error(w, "no more than 1000 channels can be changed at once", http.StatusBadRequest)
		return
	}
	config, inputs, ok := s.activeInputs(w)
	if !ok {
		return
	}
	known := make(map[string]bool, len(inputs))
	for _, input := range inputs {
		known[input.Key] = true
	}
	channelIDs := make([]string, 0, len(body.ChannelIDs))
	seen := make(map[string]bool, len(body.ChannelIDs))
	for _, channelID := range body.ChannelIDs {
		channelID = strings.TrimSpace(channelID)
		if channelID == "" || seen[channelID] {
			continue
		}
		if !known[channelID] {
			http.Error(w, "channel does not belong to the active lineup", http.StatusNotFound)
			return
		}
		seen[channelID] = true
		channelIDs = append(channelIDs, channelID)
	}
	if len(channelIDs) == 0 {
		http.Error(w, "select at least one channel", http.StatusBadRequest)
		return
	}
	draft, _, _, ready := s.buildDraft(w, r)
	if !ready {
		return
	}
	selected := make([]lineuparrbuilder.DraftChannel, 0, len(channelIDs))
	for _, channel := range draft.Channels {
		if seen[channel.ID] {
			selected = append(selected, channel)
		}
	}
	current, err := s.store.WhileCurrent(config.Fingerprint(), func() error {
		return s.builder.UpdateReviewedCategories(config.Fingerprint(), selected, body.Category)
	})
	if err != nil {
		http.Error(w, "Unable to save channel categories: "+err.Error(), http.StatusBadRequest)
		return
	}
	if !current {
		http.Error(w, "The active provider changed; reload the builder before saving", http.StatusConflict)
		return
	}
	writeLineuparrJSON(w, http.StatusOK, map[string]any{"saved": true, "updated": len(channelIDs)})
}

type lineuparrChannelProgramsResponse struct {
	ChannelID string       `json:"channelId"`
	StationID string       `json:"stationId"`
	Number    string       `json:"number"`
	Name      string       `json:"name"`
	Programs  []APIProgram `json:"programs"`
}

func (s *lineuparrServer) handleChannelPrograms(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	channelID := strings.TrimSpace(r.URL.Query().Get("channelId"))
	if channelID == "" {
		http.Error(w, "channelId is required", http.StatusBadRequest)
		return
	}
	config, inputs, ok := s.activeInputs(w)
	if !ok {
		return
	}
	var selected lineuparrbuilder.InputChannel
	found := false
	for _, input := range inputs {
		if input.Key == channelID {
			selected = input
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "channel does not belong to the active lineup", http.StatusNotFound)
		return
	}
	g := s.state.GetForSource(config.Fingerprint())
	if g == nil {
		http.Error(w, "The active lineup is still being generated", http.StatusServiceUnavailable)
		return
	}
	programs := make([]APIProgram, 0, 24)
	now := time.Now().UTC()
	for _, program := range g.Programs {
		if program.Channel != selected.StationID {
			continue
		}
		item := apiProgram(program)
		if end, err := time.Parse(time.RFC3339, item.End); err == nil && !end.After(now) {
			continue
		}
		programs = append(programs, item)
	}
	sort.Slice(programs, func(i, j int) bool { return programs[i].Start < programs[j].Start })
	if len(programs) > 24 {
		programs = programs[:24]
	}
	name := selected.CallSign
	if name == "" {
		name = selected.Affiliate
	} else if selected.Affiliate != "" && !strings.EqualFold(selected.Affiliate, selected.CallSign) {
		name += " · " + selected.Affiliate
	}
	writeLineuparrJSON(w, http.StatusOK, lineuparrChannelProgramsResponse{
		ChannelID: channelID, StationID: selected.StationID, Number: selected.Number, Name: name, Programs: programs,
	})
}

func (s *lineuparrServer) handleRemoveDuplicates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	var body struct {
		ChannelIDs *[]string `json:"channelIds"`
	}
	if !decodeLineuparrRequest(w, r, &body) {
		return
	}
	draft, config, _, ok := s.buildDraft(w, r)
	if !ok {
		return
	}
	removed := 0
	for _, suggestion := range draft.DuplicateSuggestions {
		if !suggestion.Exact {
			removed++
		}
	}
	current, err := s.store.WhileCurrent(config.Fingerprint(), func() error {
		if body.ChannelIDs != nil {
			requested := make([]string, 0, len(*body.ChannelIDs))
			seen := make(map[string]bool, len(*body.ChannelIDs))
			for _, id := range *body.ChannelIDs {
				id = strings.TrimSpace(id)
				if id != "" && !seen[id] {
					seen[id] = true
					requested = append(requested, id)
				}
			}
			removed = len(requested)
			return s.builder.RemoveSuggestedDuplicateIDs(config.Fingerprint(), draft, requested)
		}
		return s.builder.RemoveSuggestedDuplicates(config.Fingerprint(), draft)
	})
	if err != nil {
		http.Error(w, "Unable to remove suggested duplicates: "+err.Error(), http.StatusBadRequest)
		return
	}
	if !current {
		http.Error(w, "The active provider changed; reload the builder before saving", http.StatusConflict)
		return
	}
	writeLineuparrJSON(w, http.StatusOK, map[string]any{"saved": true, "removed": removed})
}

func (s *lineuparrServer) handleRestoreAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	config, _, ok := s.activeInputs(w)
	if !ok {
		return
	}
	current, err := s.store.WhileCurrent(config.Fingerprint(), func() error {
		return s.builder.RestoreAll(config.Fingerprint())
	})
	if err != nil {
		http.Error(w, "Unable to restore channels: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if !current {
		http.Error(w, "The active provider changed; reload the builder before saving", http.StatusConflict)
		return
	}
	writeLineuparrJSON(w, http.StatusOK, map[string]bool{"saved": true})
}

func (s *lineuparrServer) handleExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.customNameMu.Lock()
	defer s.customNameMu.Unlock()
	draft, _, _, ok := s.buildDraft(w, r)
	if !ok {
		return
	}
	export := lineuparrbuilder.ExportCustomizedDraft(draft)
	data, err := json.MarshalIndent(export, "", "  ")
	if err != nil {
		http.Error(w, "Unable to create Lineuparr JSON", http.StatusInternalServerError)
		return
	}
	data = append(data, '\n')
	send := func() error {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+lineuparrbuilder.ExportFilename(draft)+`"`)
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet {
			_, err := w.Write(data)
			return err
		}
		return nil
	}
	if s.commitDraft != nil {
		current, err := s.commitDraft(draft, send)
		if err != nil || !current {
			http.Error(w, "Matching inputs changed; reload before exporting", 409)
		}
	} else {
		_ = send()
	}
}

func (s *lineuparrServer) buildDraftUncached(w http.ResponseWriter, r *http.Request) (*lineuparrbuilder.Draft, appconfig.Config, []lineuparrbuilder.InputChannel, bool) {
	originalGuide := s.state.Get()
	originalState := s.builder.ReviewStateToken()
	config, inputs, additionalSources, ok := s.preparedInputs(w)
	if !ok {
		return nil, appconfig.Config{}, nil, false
	}
	draft, err := s.builder.Build(r.Context(), lineuparrbuilder.LineupContext{
		SourceFingerprint: config.Fingerprint(),
		Country:           config.Gracenote.Country,
		PostalCode:        config.Gracenote.PostalCode,
		ProviderName:      config.Gracenote.ProviderName,
		LineupID:          config.Gracenote.LineupID,
		AdditionalSources: additionalSources,
	}, inputs)
	if err != nil {
		http.Error(w, "Unable to build Lineuparr draft: "+err.Error(), http.StatusInternalServerError)
		return nil, appconfig.Config{}, nil, false
	}
	current, configured, _ := s.store.Get()
	if !configured || current.Fingerprint() != config.Fingerprint() {
		http.Error(w, "The active provider changed while the draft was building; reload and try again", http.StatusConflict)
		return nil, appconfig.Config{}, nil, false
	}
	draft.SourceFingerprint = config.Fingerprint()
	draft.ResetGeneration = s.builder.ResetGeneration()
	draft.PublicationGeneration = s.builder.PublicationGeneration()
	if s.automaticProjection != nil {
		if originalGuide != s.state.GetForSource(config.Fingerprint()) || originalState != s.builder.ReviewStateToken() {
			http.Error(w, "Matching inputs changed while building; reload the draft", 409)
			return nil, appconfig.Config{}, nil, false
		}
		s.automaticProjection(draft, config)
		if originalGuide != s.state.GetForSource(config.Fingerprint()) || originalState != s.builder.ReviewStateToken() {
			http.Error(w, "Matching inputs changed while projecting; reload the draft", 409)
			return nil, appconfig.Config{}, nil, false
		}
		draft.AutomaticLease.StateToken = originalState
		draft.AutomaticLease.GuideToken = fmt.Sprintf("%p", originalGuide)
	}
	return draft, config, inputs, true
}

func (s *lineuparrServer) applyMarketAliases(country, postalCode, preferredSourceID string, inputs []lineuparrbuilder.InputChannel, contexts ...lineupindex.EvidenceContext) []lineuparrbuilder.SourceStatus {
	if s.marketIndex == nil {
		return nil
	}
	stationIDs := make([]string, 0, len(inputs))
	for _, input := range inputs {
		if strings.TrimSpace(input.StationID) != "" {
			stationIDs = append(stationIDs, input.StationID)
		}
	}
	evidenceContext := lineupindex.EvidenceContext{Country: country, PostalCode: postalCode}
	if len(contexts) == 1 {
		evidenceContext = contexts[0]
	}
	evidenceContext.RawCallSigns = make(map[string][]string)
	for _, input := range inputs {
		evidenceContext.RawCallSigns[input.StationID] = append(evidenceContext.RawCallSigns[input.StationID], input.CallSign)
	}
	view := s.marketIndex.EvidenceForLineup(evidenceContext)
	candidates := view.AliasesForStations(stationIDs)
	// Category votes are independent of the active provider; the former
	// preferred-source override allowed one lineup to mask disagreement.
	categories := view.CategoriesForStations(stationIDs)
	matched := 0
	providerMatched := make(map[string]map[int]bool)
	providerConflicts := make(map[string]int)
	for index := range inputs {
		known := map[string]bool{normalizeAlias(inputs[index].CallSign): true, normalizeAlias(inputs[index].Affiliate): true}
		for _, value := range inputs[index].EventCallSigns {
			known[normalizeAlias(value)] = true
		}
		added := false
		for _, candidate := range candidates[inputs[index].StationID] {
			normalized := normalizeAlias(candidate.Value)
			if normalized == "" {
				continue
			}
			// Keep each provider's corroborating attribution even if its name
			// is already known. The builder deduplicates exported alias values.
			if known[normalized] && candidate.SourceID == "" {
				continue
			}
			known[normalized] = true
			method := "same Gracenote station ID across scanned lineups"
			if candidate.Kind == lineupindex.NameEventCallSign {
				method = "event callsign on the same Gracenote station ID"
			} else if candidate.Method != "" {
				method = candidate.Method
			}
			sourceID := candidate.SourceID
			if sourceID == "" {
				sourceID = "gracenote-market-index"
			}
			inputs[index].ExternalAliases = append(inputs[index].ExternalAliases, lineuparrbuilder.AttributedAlias{
				Value: candidate.Value, Source: sourceID, Method: method,
				Identity: &lineuparrbuilder.ServiceIdentityEvidence{BindingKind: candidate.BindingKind, SourceRevision: candidate.SourceRevision, Value: candidate.Value, SourceID: sourceID, SourceRowID: candidate.SourceRowID, PeerStationID: candidate.PeerStationID, RootStationID: candidate.RootSourceStationID, RootLineupKey: candidate.RootSourceLineupKey, Policy: candidate.EvidencePolicy},
			})
			if providerMatched[sourceID] == nil {
				providerMatched[sourceID] = make(map[int]bool)
			}
			providerMatched[sourceID][index] = true
			added = true
		}
		if category, ok := categories[inputs[index].StationID]; ok {
			sourceID := "same-zip-provider-evidence"
			label := "Same-ZIP official provider evidence"
			if len(category.SourceIDs) > 0 {
				sourceID = category.SourceIDs[0]
			}
			if len(category.SourceLabels) > 0 {
				label = strings.Join(category.SourceLabels, ", ")
			}
			providerCategory := &lineuparrbuilder.AttributedCategory{
				Priority: category.Priority,
				Value:    category.Value, Source: sourceID, Label: label,
				Method: strings.Join(category.Methods, "; "),
			}
			inputs[index].CategoryEvidenceMethod = providerCategory.Method
			// A provisional winner remains visible even when providers disagree.
			// Preserve that choice for the review UI; do not collapse it back to
			// Uncategorized or let a maintained identity hide the disagreement.
			if categoryMethodsNeedReview(category.Methods) {
				inputs[index].CategoryConflict = true
			}
			if inputs[index].IndependentScheduleConfirmed && !strings.EqualFold(strings.TrimSpace(inputs[index].IndependentCategory), strings.TrimSpace(providerCategory.Value)) {
				// Independent schedule evidence disagrees with the provider
				// proposal. Keep the provider-selected category visible, but it
				// remains explicitly reviewable.
				inputs[index].CategoryConflict = true
			}
			if existing := inputs[index].CategoryHint; existing != nil && existing.Priority > 0 && existing.Priority < providerCategory.Priority {
				continue
			}
			if inputs[index].CategoryConflict {
				providerConflicts[sourceID]++
				// Conflict is a review flag, not a reason to discard a supported
				// winner. Keep the selected provider vote visible so an unknown
				// channel does not regress to Uncategorized.
				inputs[index].CategoryHint = providerCategory
				if providerMatched[sourceID] == nil {
					providerMatched[sourceID] = make(map[int]bool)
				}
				providerMatched[sourceID][index] = true
				added = true
			} else if existing := inputs[index].CategoryHint; existing != nil && existing.Priority == providerCategory.Priority && existing.Source != "gracenote-schedule" && !strings.EqualFold(strings.TrimSpace(existing.Value), strings.TrimSpace(providerCategory.Value)) {
				inputs[index].CategoryHint = nil
				inputs[index].CategoryConflict = true
				providerConflicts[sourceID]++
			} else {
				inputs[index].CategoryHint = providerCategory
				if providerMatched[sourceID] == nil {
					providerMatched[sourceID] = make(map[int]bool)
				}
				providerMatched[sourceID][index] = true
				added = true
			}
		}
		if added {
			matched++
		}
	}
	snapshot := view.Snapshot()
	statuses := []lineuparrbuilder.SourceStatus{{
		ID: "gracenote-market-index", Label: "Gracenote lineup alias index", Status: "local", Matched: matched,
		Message: fmt.Sprintf("%d unique lineups indexed; eligible current-lineup assertions and independently reusable station identities; historical counts are audit-only", snapshot.Summary.Lineups),
	}}
	if snapshot.PostalScan != nil {
		for _, source := range snapshot.PostalScan.Sources {
			statuses = append(statuses, lineuparrbuilder.SourceStatus{
				ID: source.ID, Label: source.Label, URL: source.URL, Status: source.Status,
				Matched: len(providerMatched[source.ID]), Ambiguous: providerConflicts[source.ID], Message: fmt.Sprintf("%d provider joins, %d aliases and %d categories captured for ZIP %s. %s", source.Matched, source.Aliases, source.Categories, postalCode, source.Message),
			})
		}
	}
	return statuses
}

func categoryMethodsNeedReview(methods []string) bool {
	for _, method := range methods {
		if strings.Contains(strings.ToLower(method), "category review:") {
			return true
		}
	}
	return false
}

func normalizeAlias(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, strings.TrimSpace(value))
}

func (s *lineuparrServer) handleAliasIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.marketIndex == nil {
		http.Error(w, "Alias discovery is unavailable; check the application log", http.StatusServiceUnavailable)
		return
	}
	if s.aliasQueue != nil {
		s.aliasQueue.TryStart()
	}
	response := aliasIndexResponse{Snapshot: s.marketIndex.Snapshot()}
	if s.store != nil {
		config, configured, _ := s.store.Get()
		if !configured {
			http.Error(w, "Choose a provider at /setup first", http.StatusConflict)
			return
		}
		response.Snapshot = s.marketIndex.SnapshotForPostal(config.Gracenote.Country, config.Gracenote.PostalCode)
	}
	if s.aliasQueue != nil {
		response.Queue = s.aliasQueue.View()
	}
	writeLineuparrJSON(w, http.StatusOK, response)
}

func (s *lineuparrServer) handleAliasIndexRun(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		cancelled := false
		if s.aliasQueue != nil {
			cancelled = s.aliasQueue.Cancel()
		}
		writeLineuparrJSON(w, http.StatusOK, map[string]bool{"cancelled": cancelled})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.marketIndex == nil {
		http.Error(w, "Alias discovery is unavailable; check the application log", http.StatusServiceUnavailable)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	var body struct {
		lineupindex.RunRequest
		SourceFingerprint string                      `json:"sourceFingerprint,omitempty"`
		ProviderAddress   lineupindex.ProviderAddress `json:"providerAddress,omitempty"`
	}
	if !decodeLineuparrRequest(w, r, &body) {
		return
	}
	request := body.RunRequest
	if strings.EqualFold(strings.TrimSpace(request.Action), "postal") {
		if s.store == nil {
			http.Error(w, "Choose a provider at /setup first", http.StatusConflict)
			return
		}
		config, configured, _ := s.store.Get()
		if !configured {
			http.Error(w, "Choose a provider at /setup first", http.StatusConflict)
			return
		}
		request.Country = config.Gracenote.Country
		if body.SourceFingerprint != "" && body.SourceFingerprint != config.Fingerprint() {
			http.Error(w, "Provider changed; reload the page", http.StatusConflict)
			return
		}
		request.PostalCode = config.Gracenote.PostalCode
		request.NumberEvidenceLineupID = config.Gracenote.LineupID
		request.NumberEvidenceDevice = config.Gracenote.Device
		request.Language = config.Gracenote.Language
		request.AddressProvider = "" // HTTP requests use only the ZIP-wide approved families below.
		providerAddress, err := validateEphemeralProviderAddress(body.ProviderAddress, config.Gracenote.PostalCode)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if providerAddress.FormattedAddress == "" {
			raw, loadErr := s.store.Address(config.Fingerprint())
			if loadErr != nil {
				http.Error(w, loadErr.Error(), http.StatusInternalServerError)
				return
			}
			if len(raw) > 0 && json.Unmarshal(raw, &providerAddress) != nil {
				http.Error(w, "Saved address is invalid; select it again", http.StatusBadRequest)
				return
			}
		}
		names, lookupErr := s.addressProviders(r.Context(), config)
		if lookupErr != nil {
			http.Error(w, lookupErr.Error(), http.StatusBadGateway)
			return
		}
		if len(names) > 0 && (providerAddress.FormattedAddress == "" || providerAddress.StreetAddress == "") {
			http.Error(w, "Select and save a service address above the scan controls before scanning providers in this ZIP", http.StatusBadRequest)
			return
		}
		request.AddressProviders = names
		request.ProviderAddress = providerAddress
		request.ValidateSource = func() error {
			current, configured, _ := s.store.Get()
			if !configured || current.Fingerprint() != config.Fingerprint() {
				return errors.New("Provider changed; request a new provider scan")
			}
			if body.ProviderAddress.FormattedAddress == "" && len(names) > 0 {
				raw, err := s.store.Address(config.Fingerprint())
				var saved lineupindex.ProviderAddress
				if err != nil || json.Unmarshal(raw, &saved) != nil || saved != providerAddress {
					return errors.New("Saved address changed or was removed; request a new provider scan")
				}
			}
			return nil
		}
		current, _, _ := s.store.Get()
		if current.Fingerprint() != config.Fingerprint() {
			http.Error(w, "Provider changed; reload the page", http.StatusConflict)
			return
		}

	}
	if s.aliasQueue != nil {
		queueView := s.aliasQueue.View()
		if queueView.Queued {
			http.Error(w, errAliasJobAlreadyQueued.Error(), http.StatusConflict)
			return
		}
		if queueView.GuideBusy {
			queued, err := s.aliasQueue.Queue(request)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeLineuparrJSON(w, http.StatusAccepted, map[string]any{"queued": true, "queue": queued})
			return
		}
		s.aliasQueue.ClearError()
	}
	job, err := s.marketIndex.Start(request)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, lineupindex.ErrAlreadyRunning) || errors.Is(err, lineupindex.ErrNoWork) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeLineuparrJSON(w, http.StatusAccepted, map[string]any{"started": true, "job": job})
}

func validateEphemeralProviderAddress(value lineupindex.ProviderAddress, postalCode string) (lineupindex.ProviderAddress, error) {
	value.FormattedAddress = strings.Join(strings.Fields(strings.TrimSpace(value.FormattedAddress)), " ")
	value.StreetAddress = strings.Join(strings.Fields(strings.TrimSpace(value.StreetAddress)), " ")
	value.City = strings.Join(strings.Fields(strings.TrimSpace(value.City)), " ")
	value.State = strings.Join(strings.Fields(strings.TrimSpace(value.State)), " ")
	value.PostalCode = strings.Join(strings.Fields(strings.TrimSpace(value.PostalCode)), " ")
	value.CountryCode = strings.ToUpper(strings.TrimSpace(value.CountryCode))
	if value.FormattedAddress == "" {
		return lineupindex.ProviderAddress{}, nil
	}
	if len(value.FormattedAddress) > 300 || len(value.StreetAddress) > 180 || len(value.City) > 100 || len(value.State) > 100 || len(value.PostalCode) > 20 || len(value.CountryCode) > 2 {
		return lineupindex.ProviderAddress{}, errors.New("provider address is too long")
	}
	if postalCode = strings.TrimSpace(postalCode); postalCode != "" {
		selected := compactLocationValue(value.PostalCode)
		active := compactLocationValue(postalCode)
		matches := selected == active
		if value.CountryCode == "US" && len(active) == 5 && len(selected) == 9 {
			matches = strings.HasPrefix(selected, active)
		}
		if !matches {
			return lineupindex.ProviderAddress{}, errors.New("provider address must match the active lineup postal code")
		}
	}
	return value, nil
}

func compactLocationValue(value string) string {
	return strings.Map(func(character rune) rune {
		if unicode.IsLetter(character) || unicode.IsDigit(character) {
			return unicode.ToUpper(character)
		}
		return -1
	}, value)
}

func (s *lineuparrServer) handleAliasIndexStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.marketIndex == nil {
		http.Error(w, "Alias discovery is unavailable; check the application log", http.StatusServiceUnavailable)
		return
	}
	writeLineuparrJSON(w, http.StatusOK, map[string]bool{"stopping": s.marketIndex.Stop()})
}

func (s *lineuparrServer) activeInputs(w http.ResponseWriter) (appconfig.Config, []lineuparrbuilder.InputChannel, bool) {
	config, configured, _ := s.store.Get()
	if !configured {
		http.Error(w, "Choose a provider at /setup first", http.StatusConflict)
		return appconfig.Config{}, nil, false
	}
	g := s.state.GetForSource(config.Fingerprint())
	if g == nil {
		w.Header().Set("Retry-After", "30")
		http.Error(w, "The active lineup is still being generated", http.StatusServiceUnavailable)
		return appconfig.Config{}, nil, false
	}
	channels := g.LineupChannels
	if len(channels) == 0 {
		channels = g.Channels
	}
	categoryHints := s.weekdayCategoryHints(g, config)
	tmdbScan := s.builder.TMDBCategoryScan(config.Fingerprint())
	if currentRevision, _ := tmdbGuideRevision(s.categoryEvidenceGuide(g)); tmdbScan.Revision == "" || currentRevision != tmdbScan.Revision || !s.tmdbScanTimezoneCurrent(config, tmdbScan) {
		// A persisted confirmation is evidence-bound. Keep any old proposal
		// visible for compatibility, but never let it clear current review until
		// the same guide evidence is scanned again.
		tmdbScan.IndependentCategories = nil
		for id, hint := range tmdbScan.Categories {
			hint.IndependentConfirmation = false
			hint.IndependentCategories = nil
			tmdbScan.Categories[id] = hint
		}
	}
	tmdbCategories := tmdbScan.Categories
	inputs := make([]lineuparrbuilder.InputChannel, 0, len(channels))
	for _, channel := range channels {
		input := lineupInput(channel)
		if independent := tmdbScan.IndependentCategories[channel.ID]; len(independent) > 0 {
			input.IndependentCategories = append([]string(nil), independent...)
			input.IndependentScheduleConfirmed = true
		}
		if hint := categoryHints[channel.ID]; hint != nil {
			if hint.Value != "" {
				input.CategoryHint = hint
			}
			input.IndependentCategories = mergeConfirmedCategories(input.IndependentCategories, hint.IndependentCategories)
			if len(hint.IndependentCategories) > 0 {
				input.IndependentScheduleConfirmed = true
			}
			if hint.IndependentConfirmation {
				input.IndependentCategory = hint.Value
				input.IndependentScheduleConfirmed = true
			}
		}
		if hint, ok := tmdbCategories[channel.ID]; ok && preferTMDBCategoryHint(input.CategoryHint, hint) {
			copy := hint
			input.CategoryHint = &copy
		}
		if hint, ok := tmdbCategories[channel.ID]; ok && hint.IndependentConfirmation {
			input.IndependentCategory = hint.Value
			input.IndependentCategories = mergeConfirmedCategories(input.IndependentCategories, hint.IndependentCategories)
			input.IndependentScheduleConfirmed = true
		}
		inputs = append(inputs, input)
	}
	if err := s.builder.StabilizePlacementKeys(config.Fingerprint(), inputs); err != nil {
		http.Error(w, "Unable to save ambiguous LineupARR placement keys", http.StatusInternalServerError)
		return appconfig.Config{}, nil, false
	}
	return config, inputs, true
}

func preferTMDBCategoryHint(existing *lineuparrbuilder.AttributedCategory, candidate lineuparrbuilder.AttributedCategory) bool {
	if existing == nil {
		return true
	}
	if candidate.Priority > 0 && (existing.Priority == 0 || candidate.Priority < existing.Priority) {
		return true
	}
	return candidate.Priority == existing.Priority && candidate.Source == "tmdb-language-schedule" && candidate.Value == channelcategory.International
}

const (
	scheduleCategoryMinimumPrograms = 8
	scheduleCategoryMinimumMinutes  = 360
	scheduleCategoryMinimumShare    = 70
)

type scheduleCategoryProfile struct {
	programs int
	minutes  int
	byFilter map[string]int
}

func scheduleCategoryHints(g *guide.TVGuide) map[string]*lineuparrbuilder.AttributedCategory {
	profiles := make(map[string]*scheduleCategoryProfile)
	for _, program := range g.Programs {
		channelID := strings.TrimSpace(program.Channel)
		minutes, err := strconv.Atoi(strings.TrimSpace(program.Length))
		if channelID == "" || err != nil || minutes <= 0 {
			continue
		}
		profile := profiles[channelID]
		if profile == nil {
			profile = &scheduleCategoryProfile{byFilter: make(map[string]int)}
			profiles[channelID] = profile
		}
		profile.programs++
		profile.minutes += minutes
		seenFilters := make(map[string]bool)
		// This legacy, conservative proposal helper predates the independent
		// schedule assessor. It remains proposal-only (never priority-1
		// confirmation); the active independent path uses Program.RawFilters.
		for _, category := range program.Categories {
			filter := strings.ToLower(strings.TrimSpace(category.Name))
			switch filter {
			case "sports", "news", "movie", "family":
				if !seenFilters[filter] {
					profile.byFilter[filter] += minutes
					seenFilters[filter] = true
				}
			}
		}
	}

	channels := make(map[string]guide.Channel)
	for _, channel := range g.Channels {
		channels[channel.ID] = channel
	}
	for _, channel := range g.LineupChannels {
		channels[channel.ID] = channel
	}

	hints := make(map[string]*lineuparrbuilder.AttributedCategory)
	for channelID, profile := range profiles {
		if profile.programs < scheduleCategoryMinimumPrograms || profile.minutes < scheduleCategoryMinimumMinutes {
			continue
		}
		filter, filterMinutes := dominantScheduleFilter(profile.byFilter)
		share := filterMinutes * 100 / profile.minutes
		if filter == "" || share < scheduleCategoryMinimumShare {
			continue
		}
		category := mapScheduleFilter(filter, channels[channelID])
		if category == "" {
			continue
		}
		hints[channelID] = &lineuparrbuilder.AttributedCategory{
			Value:  category,
			Source: "gracenote-schedule",
			Label:  "Gracenote schedule profile",
			Method: fmt.Sprintf("%d%% of scheduled minutes use Gracenote %s filter", share, filter),
		}
	}
	return hints
}

func dominantScheduleFilter(minutesByFilter map[string]int) (string, int) {
	bestFilter := ""
	bestMinutes := 0
	for _, filter := range []string{"sports", "news", "movie", "family"} {
		if minutesByFilter[filter] > bestMinutes {
			bestFilter = filter
			bestMinutes = minutesByFilter[filter]
		}
	}
	return bestFilter, bestMinutes
}

func mapScheduleFilter(filter string, channel guide.Channel) string {
	switch filter {
	case "sports":
		return "Sports"
	case "news":
		return "News"
	case "movie":
		return "Movies"
	case "family":
		if looksLikeKidsChannel(channel) {
			return "Kids"
		}
	}
	return ""
}

func looksLikeKidsChannel(channel guide.Channel) bool {
	parts := []string{channel.CallSign, channel.Affiliate}
	for _, displayName := range channel.DisplayNames {
		parts = append(parts, displayName.Name)
	}
	compact := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, strings.Join(parts, " "))
	for _, marker := range []string{
		"babyfirst", "boomerang", "cartoonnetwork", "disney", "nickelodeon", "nickjr", "nicktoons", "niktoon", "pbskids", "sprout", "teennick", "universalkids",
	} {
		if strings.Contains(compact, marker) {
			return true
		}
	}
	return false
}

func lineupInput(channel guide.Channel) lineuparrbuilder.InputChannel {
	key := strings.TrimSpace(channel.PlacementID)
	if key == "" {
		key = strings.Join([]string{channel.ID, channel.ChannelNo, channel.CallSign}, "|")
	}
	callSign := html.UnescapeString(channel.CallSign)
	if callSign == "" && len(channel.DisplayNames) >= 3 {
		callSign = html.UnescapeString(channel.DisplayNames[2].Name)
	}
	number := html.UnescapeString(channel.ChannelNo)
	if number == "" && len(channel.DisplayNames) >= 2 {
		number = html.UnescapeString(channel.DisplayNames[1].Name)
	}
	return lineuparrbuilder.InputChannel{
		Key:            key,
		StationID:      channel.ID,
		PlacementID:    channel.PlacementID,
		Number:         number,
		CallSign:       callSign,
		Affiliate:      html.UnescapeString(channel.Affiliate),
		EventCallSigns: append([]string(nil), channel.EventCallSigns...),
	}
}

func requireJSONContentType(w http.ResponseWriter, r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return false
	}
	return true
}

func decodeLineuparrRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		http.Error(w, "Invalid request: "+err.Error(), http.StatusBadRequest)
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "Invalid request: request must contain one JSON object", http.StatusBadRequest)
		return false
	}
	return true
}

func writeLineuparrJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(value)
}

func (s *lineuparrServer) handleAlias(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	var body struct {
		ChannelID  string `json:"channelId"`
		Alias      string `json:"alias"`
		Suppressed bool   `json:"suppressed"`
	}
	if !decodeLineuparrRequest(w, r, &body) {
		return
	}
	body.ChannelID = strings.TrimSpace(body.ChannelID)
	body.Alias = strings.TrimSpace(body.Alias)
	draft, config, _, ok := s.buildDraft(w, r)
	if !ok {
		return
	}
	known := false
	for _, channel := range draft.Channels {
		if channel.ID != body.ChannelID {
			continue
		}
		evidence := channel.AliasEvidence
		if !body.Suppressed {
			evidence = channel.SuppressedAliasEvidence
		}
		for _, item := range evidence {
			if strings.EqualFold(item.Value, body.Alias) {
				known = true
				break
			}
		}
		break
	}
	if !known {
		http.Error(w, "alias does not belong to the active channel state", http.StatusNotFound)
		return
	}
	current, err := s.store.WhileCurrent(config.Fingerprint(), func() error {
		return s.builder.SetAliasSuppressed(config.Fingerprint(), body.ChannelID, body.Alias, body.Suppressed)
	})
	if err != nil {
		http.Error(w, "Unable to save alias choice: "+err.Error(), http.StatusBadRequest)
		return
	}
	if !current {
		http.Error(w, "The active provider changed; reload the builder before saving", http.StatusConflict)
		return
	}
	writeLineuparrJSON(w, http.StatusOK, map[string]bool{"saved": true})
}
