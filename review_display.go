package main

import (
	"strings"

	"github.com/daniel-widrick/GraceNoteScraper/appconfig"
	"github.com/daniel-widrick/GraceNoteScraper/dispatcharr"

	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
)

// reviewDisplayName is presentation only. The draft's canonical name and matcher
// input are never replaced. Current eligible service families outrank historical
// aliases, even when an old alias is longer or has more provider provenance.
func reviewDisplayName(c builder.DraftChannel) string {
	name, _ := resolveReviewDisplayName(c)
	return name
}

func resolveReviewDisplayName(c builder.DraftChannel) (string, bool) {
	return builder.ResolveReviewDisplayName(c)
}

// reviewIdentity is shared by both backend origins, alternatives and history.
// It carries presentation facts only; saved/exported identities remain unchanged.
type reviewIdentity struct {
	TargetFeed        reviewFeed         `json:"targetFeed"`
	StreamFeeds       []reviewStreamFeed `json:"streamFeeds"`
	IdentityConflicts []string           `json:"identityConflicts,omitempty"`
}
type reviewFeed struct {
	Region         string `json:"region"`
	ProvenanceKind string `json:"provenanceKind,omitempty"`
	Reason         string `json:"reason,omitempty"`
}
type reviewStreamFeed struct {
	Name string `json:"name"`
	reviewFeed
}

func presentReviewIdentity(c builder.DraftChannel, names []string, feeds, codes map[string]dispatcharr.FeedIdentity) reviewIdentity {
	convert := func(f dispatcharr.FeedIdentity) reviewFeed {
		region := f.Region
		if region != "east" && region != "west" {
			region = "unknown"
		}
		if strings.Contains(strings.ToLower(f.Evidence), "conflict") || strings.Contains(f.Evidence, "mixed") {
			region = "conflicting"
		}
		kind := "verified"
		if region == "unknown" || region == "conflicting" {
			kind = "unresolved"
		}
		if strings.Contains(f.Evidence, "USER-ATTESTED") {
			kind = "user-attested"
		}
		return reviewFeed{region, kind, f.Evidence}
	}
	result := reviewIdentity{TargetFeed: convert(feeds[c.ID]), StreamFeeds: []reviewStreamFeed{}}
	for _, name := range names {
		result.StreamFeeds = append(result.StreamFeeds, reviewStreamFeed{name, convert(dispatcharr.StreamFeedForTarget(name, codes, feeds[c.ID]))})
	}
	// A descriptor intentionally does not suppress contradictory active evidence.
	for _, e := range c.SupplementalEvidence {
		if e.RootStationID != c.StationID {
			continue
		}
		for _, a := range c.AliasEvidence {
			for _, method := range a.Methods {
				if (strings.Contains(method, "provider-local number") || strings.Contains(method, "provider-local channel number") || strings.Contains(method, "number-policy-provider-alias-v3")) && !strings.EqualFold(a.Value, e.Value) {
					result.IdentityConflicts = appendUniqueReviewString(result.IdentityConflicts, "Provider name conflicts: "+a.Value)
				}
			}
		}
	}
	return result
}
func enrichReviewGroup(g dispatcharr.CandidateGroup, current map[string]builder.DraftChannel, feeds, codes map[string]dispatcharr.FeedIdentity) unifiedReviewItem {
	alternatives := []unifiedReviewItem{}
	for _, a := range g.Alternatives {
		alternatives = append(alternatives, enrichReviewGroup(a, current, feeds, codes))
	}
	g.Alternatives = nil
	return unifiedReviewItem{CandidateGroup: g, reviewIdentity: presentReviewIdentity(current[g.ChannelID], g.StreamNames, feeds, codes), Alternatives: alternatives}
}

type unifiedReviewItem struct {
	dispatcharr.CandidateGroup
	reviewIdentity
	Alternatives []unifiedReviewItem `json:"alternatives,omitempty"`
}

func reviewIdentityCatalog(draft *builder.Draft, config appconfig.Config) (map[string]builder.DraftChannel, map[string]dispatcharr.FeedIdentity, map[string]dispatcharr.FeedIdentity) {
	current := map[string]builder.DraftChannel{}
	for _, c := range draft.Channels {
		current[c.ID] = c
	}
	feeds, codes := stationFeedCatalog(draft, config)
	return current, feeds, codes
}

// Raw variants are presentation evidence. Keep bytes/spelling intact even when
// grouping and consumer decisions deliberately use a normalized literal key.
func appendExactReviewName(values []string, raw string) []string {
	for _, value := range values {
		if value == raw {
			return values
		}
	}
	return append(values, raw)
}
func exactReviewGroupNames(g dispatcharr.CandidateGroup, candidates map[string]dispatcharr.Candidate) dispatcharr.CandidateGroup {
	names := []string{}
	for _, key := range g.CandidateKeys {
		if c, ok := candidates[key]; ok {
			names = appendExactReviewName(names, c.StreamName)
		}
	}
	if len(names) > 0 {
		g.Alias = names[0]
		g.StreamNames = names
	}
	for i := range g.Alternatives {
		g.Alternatives[i] = exactReviewGroupNames(g.Alternatives[i], candidates)
	}
	return g
}
