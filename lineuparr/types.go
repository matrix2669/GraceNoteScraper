package lineuparr

import "time"

const CurrentStateVersion = 2

// LineupContext describes the active Gracenote provider without coupling this
// package to the application's persisted configuration type.
type LineupContext struct {
	SourceFingerprint string
	Country           string
	PostalCode        string
	ProviderName      string
	LineupID          string
	AdditionalSources []SourceStatus
	capturedSources   *SourceCapture
}

// InputChannel is one provider lineup position. Multiple positions may point
// at the same Gracenote station ID; keeping them separate is what lets the user
// decide whether an SD/HD pair should remain in the export.
type InputChannel struct {
	AmbiguousLegacyPlacement bool
	SupplementalEvidence     []ServiceIdentityEvidence
	CanonicalNameCandidates  []AttributedAlias
	Key                      string
	StationID                string
	PlacementID              string
	Number                   string
	CallSign                 string
	Affiliate                string
	EventCallSigns           []string
	PreferredName            *AttributedAlias
	CategoryHint             *AttributedCategory
	CategoryConflict         bool
	// Independent schedule support is kept separate from CategoryHint. A
	// provider category may be the selected proposal while the guide schedule
	// independently confirms it (or disagrees and keeps review open).
	IndependentCategory          string
	IndependentCategories        []string
	IndependentScheduleConfirmed bool
	CategoryEvidenceMethod       string
	ExternalAliases              []AttributedAlias
}

type AttributedAlias struct {
	Identity *ServiceIdentityEvidence

	Value  string
	Source string
	Method string
}

type AttributedCategory struct {
	Priority                int
	Value                   string
	Source                  string
	Label                   string
	Method                  string
	IndependentConfirmation bool     `json:"independentConfirmation,omitempty"`
	IndependentCategories   []string `json:"independentCategories,omitempty"`
}

type AliasEvidence struct {
	DerivedFrom []string `json:"derivedFrom,omitempty"`
	Value       string   `json:"value"`
	Sources     []string `json:"sources"`
	Methods     []string `json:"methods"`
}

type IdentifierEvidence struct {
	Value   string   `json:"value"`
	Sources []string `json:"sources"`
	Methods []string `json:"methods"`
}

// ServiceIdentityEvidence keeps source/row/pair associations intact. It is
// separate from flattened alias labels and never authorizes channel removal.
type ServiceIdentityEvidence struct {
	// PresentationName corrects an editor label without changing retrieval Value.
	PresentationName string `json:"presentationName,omitempty"`
	Feed             string `json:"feed,omitempty"`
	ServiceFamily    string `json:"serviceFamily,omitempty"`
	BindingKind      string `json:"bindingKind,omitempty"`
	SourceRevision   string `json:"sourceRevision,omitempty"`
	Value            string `json:"value"`
	SourceID         string `json:"sourceId"`
	SourceRowID      string `json:"sourceRowId,omitempty"`
	PeerStationID    string `json:"peerStationId,omitempty"`
	RootStationID    string `json:"rootStationId,omitempty"`
	RootLineupKey    string `json:"rootLineupKey,omitempty"`
	Policy           string `json:"policy"`
}

type DraftChannel struct {
	SupplementalEvidence        []ServiceIdentityEvidence `json:"supplementalEvidence,omitempty"`
	SupplementalAliases         []string                  `json:"supplementalAliases,omitempty"`
	SupplementalExcludedAliases []string                  `json:"supplementalExcludedAliases,omitempty"`
	ServiceEvidence             []ServiceIdentityEvidence `json:"serviceEvidence,omitempty"`
	InclusionChoice             *bool                     `json:"inclusionChoice,omitempty"`

	CategoryPriority         int                  `json:"categoryPriority"`
	NeedsCategoryReview      bool                 `json:"needsCategoryReview"`
	CategoryReview           *CategoryReview      `json:"categoryReview,omitempty"`
	ID                       string               `json:"id"`
	StationID                string               `json:"stationId,omitempty"`
	PlacementID              string               `json:"placementId,omitempty"`
	Number                   string               `json:"number"`
	Name                     string               `json:"name"`
	DefaultExportName        string               `json:"defaultExportName,omitempty"`
	EffectiveExportName      string               `json:"effectiveExportName,omitempty"`
	CustomName               string               `json:"customName,omitempty"`
	CustomNameConflict       bool                 `json:"customNameConflict,omitempty"`
	CustomNameShared         bool                 `json:"customNameShared,omitempty"`
	OriginalName             string               `json:"originalName"`
	CallSign                 string               `json:"callSign,omitempty"`
	Affiliate                string               `json:"affiliate,omitempty"`
	Category                 string               `json:"category"`
	Included                 bool                 `json:"included"`
	Aliases                  []string             `json:"aliases,omitempty"`
	AutomaticExcludedAliases []string             `json:"automaticExcludedAliases,omitempty"`
	ExcludedAliases          []string             `json:"excludedAliases,omitempty"`
	AliasEvidence            []AliasEvidence      `json:"aliasEvidence,omitempty"`
	InactiveAliasEvidence    []AliasEvidence      `json:"inactiveAliasEvidence,omitempty"`
	SuppressedAliasEvidence  []AliasEvidence      `json:"suppressedAliasEvidence,omitempty"`
	EPGIDs                   []string             `json:"epgIds,omitempty"`
	EPGIDEvidence            []IdentifierEvidence `json:"epgIdEvidence,omitempty"`
	NameSource               string               `json:"nameSource"`
	NameMethod               string               `json:"nameMethod"`
	NameDiagnostic           string               `json:"nameDiagnostic,omitempty"`
	CategorySource           string               `json:"categorySource"`
	CategoryMethod           string               `json:"categoryMethod,omitempty"`
	MatchedSources           []string             `json:"matchedSources,omitempty"`
	DuplicateOf              string               `json:"duplicateOf,omitempty"`
	DuplicateReason          string               `json:"duplicateReason,omitempty"`
}

type DuplicateSuggestion struct {
	Exact        bool   `json:"exact,omitempty"`
	RemoveID     string `json:"removeId"`
	RemoveNumber string `json:"removeNumber"`
	RemoveName   string `json:"removeName"`
	KeepID       string `json:"keepId"`
	KeepNumber   string `json:"keepNumber"`
	KeepName     string `json:"keepName"`
	Reason       string `json:"reason"`
}

type DuplicateGroup struct {
	ChannelIDs []string `json:"channelIds"`
	KeepID     string   `json:"keepId"`
}

type SourceStatus struct {
	ID           string        `json:"id"`
	Label        string        `json:"label"`
	URL          string        `json:"url,omitempty"`
	Status       string        `json:"status"`
	Access       string        `json:"access,omitempty"`
	LocationMode string        `json:"locationMode,omitempty"`
	Matched      int           `json:"matched"`
	Ambiguous    int           `json:"ambiguous,omitempty"`
	Message      string        `json:"message,omitempty"`
	RelatedIDs   []string      `json:"relatedIds,omitempty"`
	Matches      []SourceMatch `json:"matches,omitempty"`
}

type SourceMatch struct {
	ChannelID string   `json:"channelId"`
	Number    string   `json:"number"`
	CallSign  string   `json:"callSign,omitempty"`
	Name      string   `json:"name"`
	Category  string   `json:"category,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
	EPGIDs    []string `json:"epgIds,omitempty"`
	Methods   []string `json:"methods,omitempty"`
}

type AutomaticMatchLease struct {
	CanonicalToken      string
	EvidenceBound       bool
	IndexRevision       uint64
	TMDBRevision        uint64
	ConfigurationToken  string
	StateToken          string
	SnapshotToken       string
	InventoryToken      string
	DispatchFingerprint string
	GuideToken          string
}

// CanonicalNameProposal is derived evidence only, not a user decision or export.
type CanonicalNameProposal struct {
	TargetID     string                  `json:"targetId"`
	BeforeName   string                  `json:"beforeName"`
	BeforeSource string                  `json:"beforeSource"`
	BeforeMethod string                  `json:"beforeMethod"`
	ProposedName string                  `json:"proposedName"`
	Descriptor   string                  `json:"descriptor"`
	Source       string                  `json:"source"`
	Method       string                  `json:"method"`
	Proof        ServiceIdentityEvidence `json:"proof"`
	Hash         string                  `json:"hash"`
	Status       string                  `json:"status"`
	Reason       string                  `json:"reason,omitempty"`
}

type Draft struct {
	CanonicalNameProposals    []CanonicalNameProposal `json:"canonicalNameProposals,omitempty"`
	SourceCapture             *SourceCapture          `json:"-"`
	SupplementalMessage       string                  `json:"supplementalMessage,omitempty"`
	SupplementalDecisionCount int                     `json:"supplementalDecisionCount"`
	ResetGeneration           uint64                  `json:"resetGeneration"`
	PublicationGeneration     uint64                  `json:"publicationGeneration"`
	AutomaticLease            *AutomaticMatchLease    `json:"-"`
	AutomaticMatchingStatus   string                  `json:"automaticMatchingStatus,omitempty"`
	AutomaticMatchingMessage  string                  `json:"automaticMatchingMessage,omitempty"`
	AutomaticExclusionCount   int                     `json:"automaticExclusionCount"`
	SourceFingerprint         string                  `json:"sourceFingerprint"`
	GeneratedAt               time.Time               `json:"generatedAt"`
	Package                   string                  `json:"package"`
	ProviderName              string                  `json:"providerName"`
	PostalCode                string                  `json:"postalCode"`
	LineupID                  string                  `json:"lineupId"`
	CountryCode               string                  `json:"countryCode"`
	Channels                  []DraftChannel          `json:"channels"`
	DuplicateSuggestions      []DuplicateSuggestion   `json:"duplicateSuggestions"`
	DuplicateGroups           []DuplicateGroup        `json:"duplicateGroups"`
	Sources                   []SourceStatus          `json:"sources"`
	Categories                []string                `json:"categories"`
	Total                     int                     `json:"total"`
	Included                  int                     `json:"included"`
	Excluded                  int                     `json:"excluded"`
	AliasCount                int                     `json:"aliasCount"`
	Categorized               int                     `json:"categorized"`
	Uncategorized             int                     `json:"uncategorized"`
	CustomizationSignature    string                  `json:"customizationSignature"`
	ExportSignatures          ExportSignatures        `json:"exportSignatures"`
}

type ExportSignatures struct {
	Included   string                         `json:"included"`
	Aliases    string                         `json:"aliases"`
	Categories string                         `json:"categories"`
	Rows       map[string]ExportRowSignatures `json:"rows,omitempty"`
}

type ExportRowSignatures struct {
	Count      int      `json:"count"`
	Aliases    []string `json:"aliases"`
	Categories []string `json:"categories"`
}

type ChannelNameIdentity struct {
	StationID   string `json:"stationId"`
	PlacementID string `json:"placementId"`
	Number      string `json:"number"`
	CallSign    string `json:"callSign"`
}

type CustomNameOverride struct {
	Name     string              `json:"name"`
	Identity ChannelNameIdentity `json:"identity"`
}

type ChannelUpdate struct {
	CustomNameIdentity *ChannelNameIdentity `json:"customNameIdentity,omitempty"`
	CustomName         *string              `json:"customName,omitempty"`
	Review             *CategoryReview      `json:"-"`
	Included           *bool                `json:"included,omitempty"`
	Category           *string              `json:"category,omitempty"`
}

type ChannelOverride struct {
	CategoryReview    *CategoryReview `json:"categoryReview,omitempty"`
	Included          *bool           `json:"included,omitempty"`
	Category          string          `json:"category,omitempty"`
	SuppressedAliases []string        `json:"suppressedAliases,omitempty"`
}

type MatchDecision struct {
	ReviewKind             string    `json:"reviewKind,omitempty"`
	MatcherVersion         string    `json:"matcherVersion,omitempty"`
	Key                    string    `json:"key"`
	Decision               string    `json:"decision"`
	DispatcharrFingerprint string    `json:"dispatcharrFingerprint"`
	StreamFingerprint      string    `json:"streamFingerprint"`
	StreamKey              string    `json:"streamKey"`
	StreamID               int64     `json:"streamId"`
	M3UAccountID           int64     `json:"m3uAccountId"`
	ChannelID              string    `json:"channelId"`
	ChannelNumber          string    `json:"channelNumber"`
	ChannelName            string    `json:"channelName"`
	StreamName             string    `json:"streamName"`
	NormalizedAlias        string    `json:"normalizedAlias,omitempty"`
	TVGID                  string    `json:"tvgId,omitempty"`
	Score                  int       `json:"score"`
	NameScore              int       `json:"nameScore,omitempty"`
	Reason                 string    `json:"reason"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

type State struct {
	ReplacedReviewChoices []ReplacedReviewChoice          `json:"replacedReviewChoices,omitempty"`
	PlacementCollisions   map[string]map[string]bool      `json:"placementCollisions,omitempty"`
	Lifecycle             *LifecycleState                 `json:"lifecycle,omitempty"`
	SupplementalDecisions map[string]SupplementalDecision `json:"supplementalDecisions,omitempty"`
	ResetGeneration       uint64                          `json:"resetGeneration,omitempty"`
	PublicationGeneration uint64                          `json:"publicationGeneration,omitempty"`
	TMDBCategoryScan      TMDBCategoryScan                `json:"tmdbCategoryScan,omitempty"`
	Version               int                             `json:"version"`
	SourceFingerprint     string                          `json:"sourceFingerprint"`
	Channels              map[string]ChannelOverride      `json:"channels,omitempty"`
	MatchDecisions        map[string]MatchDecision        `json:"matchDecisions,omitempty"`
	Workflow              WorkflowProgress                `json:"workflow,omitempty"`
	CustomNameState
}

// CustomNameState keeps display-only overrides out of decision-state fields.
type CustomNameState struct {
	CustomNameSourceFingerprint string                        `json:"customNameSourceFingerprint,omitempty"`
	CustomNames                 map[string]CustomNameOverride `json:"customNames,omitempty"`
}

type WorkflowProgress struct {
	TMDBDisposition          string    `json:"tmdbDisposition,omitempty"`
	TMDBCompletedAt          time.Time `json:"tmdbCompletedAt,omitempty,omitzero"`
	CustomizationSignature   string    `json:"customizationSignature,omitempty"`
	CustomizationCompletedAt time.Time `json:"customizationCompletedAt,omitempty,omitzero"`
}

type ExportFile struct {
	Package     string                     `json:"package"`
	Date        string                     `json:"date"`
	Description string                     `json:"description"`
	Source      string                     `json:"source"`
	Notes       string                     `json:"notes,omitempty"`
	Categories  map[string][]ExportChannel `json:"categories"`
}

type ExportChannel struct {
	// Internal correlation survives export sorting but never enters consumer JSON.
	ChannelID       string   `json:"-"`
	Name            string   `json:"name"`
	Number          any      `json:"number"`
	Aliases         []string `json:"aliases,omitempty"`
	ExcludedAliases []string `json:"excluded_aliases,omitempty"`
	EPGIDs          []string `json:"epg_ids,omitempty"`
}
