package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"html"
	"regexp"
	"strings"

	"github.com/daniel-widrick/GraceNoteScraper/appconfig"
	"github.com/daniel-widrick/GraceNoteScraper/guide"
	builder "github.com/daniel-widrick/GraceNoteScraper/lineuparr"
	"github.com/daniel-widrick/GraceNoteScraper/lineupindex"
	"github.com/daniel-widrick/GraceNoteScraper/providersource"
)

// The editor adds a callsign separately. These patterns apply only to a
// proven feed's directional annotation, never to a callsign or station ID.
var (
	editorEastSuffix  = regexp.MustCompile(`(?i)\s+(?:[-–—]\s*East|\(East\))\s*$`)
	editorFeedWord    = regexp.MustCompile(`(?i)\b(east|west|eastern|western|pacific)\b`)
	editorPacificWord = regexp.MustCompile(`(?i)\b(pacific|west|western)\b`)
)

func editorStationName(ch builder.DraftChannel) string {
	label, descriptive := resolveReviewDisplayName(ch)
	name := strings.TrimSpace(label)
	if name == "" || !descriptive {
		return ""
	}
	region := ""
	for _, e := range ch.ServiceEvidence {
		if e.RootStationID != ch.StationID || e.ServiceFamily == "" || e.SourceID == "" || e.SourceRowID == "" || e.SourceRevision == "" {
			continue
		}
		feed := strings.ToLower(e.Feed)
		if feed != "east" && feed != "west" && feed != "pacific" {
			continue
		}
		for _, a := range ch.AliasEvidence {
			if a.Value != e.Value {
				continue
			}
			for _, source := range a.Sources {
				if source != e.SourceID {
					continue
				}
				if region != "" && region != feed {
					return name
				}
				region = feed
			}
		}
	}
	switch region {
	case "east":
		name = strings.TrimSpace(editorEastSuffix.ReplaceAllString(name, ""))
	case "west":
		if !editorFeedWord.MatchString(name) {
			name += " West"
		}
	case "pacific":
		if !editorPacificWord.MatchString(name) {
			name += " Pacific"
		}
	}
	return name
}

// xmltvStationNames resolves the editor's presentation from the same local
// lineup evidence, without fetching external catalogs or contacting Dispatcharr.
// The original guide, its programs, and LineupARR export identity are untouched.
func (s *lineuparrServer) xmltvStationNames(ctx context.Context, g *guide.TVGuide, config appconfig.Config) *guide.TVGuide {
	if s == nil || s.builder == nil || g == nil {
		return g
	}
	channels := g.LineupChannels
	if len(channels) == 0 {
		channels = g.Channels
	}
	inputs := make([]builder.InputChannel, len(channels))
	for i, ch := range channels {
		inputs[i] = lineupInput(ch)
	}
	fingerprint := config.Fingerprint()
	s.builder.PreviewPlacementKeys(fingerprint, inputs)
	sources := s.attachEditorNameEvidence(config, inputs)
	draft, err := s.builder.BuildFromCachedSources(ctx, builder.LineupContext{
		SourceFingerprint: fingerprint,
		Country:           config.Gracenote.Country, PostalCode: config.Gracenote.PostalCode,
		ProviderName: config.Gracenote.ProviderName, LineupID: config.Gracenote.LineupID,
		AdditionalSources: sources,
	}, inputs)
	if err != nil {
		return g
	}
	return guideWithEditorStationNames(g, draft.Channels)
}

func (s *lineuparrServer) attachEditorNameEvidence(config appconfig.Config, inputs []builder.InputChannel) []builder.SourceStatus {
	sources := builder.ApplyProviderGuideAliasesForLineup(config.Gracenote.ProviderName, config.Gracenote.Location, config.Gracenote.PostalCode, inputs)
	sources = append(sources, s.builder.ApplyEmbeddedCatalogs(inputs)...)
	return append(sources, s.applyMarketAliases(config.Gracenote.Country, config.Gracenote.PostalCode, providersource.OfficialSourceID(config.Gracenote.ProviderName), inputs, lineupindex.EvidenceContext{
		Country: config.Gracenote.Country, PostalCode: config.Gracenote.PostalCode, LineupID: config.Gracenote.LineupID,
		Device: config.Gracenote.Device, Headend: config.Gracenote.HeadendID, Language: config.Gracenote.Language, Fingerprint: config.Fingerprint(),
	})...)
}

func guideWithEditorStationNames(g *guide.TVGuide, draft []builder.DraftChannel) *guide.TVGuide {
	type channelKey struct{ station, number, callSign string }
	keyFor := func(station, number, callSign string) channelKey {
		station, number, callSign = builder.NormalizeStationPlacement(station, number, callSign)
		return channelKey{station, number, callSign}
	}
	type label struct {
		name     string
		conflict bool
	}
	labels := make(map[channelKey]label, len(draft))
	for _, ch := range draft {
		key := keyFor(ch.StationID, ch.Number, ch.CallSign)
		if key.station == "" {
			continue
		}
		name := editorStationName(ch)
		if name == "" || strings.EqualFold(name, ch.CallSign) || strings.EqualFold(name, "null") {
			continue
		}
		prior := labels[key]
		labels[key] = label{name, prior.conflict || prior.name != "" && prior.name != name}
	}
	result := *g
	result.Channels = append([]guide.Channel(nil), g.Channels...)
	for i := range result.Channels {
		ch := &result.Channels[i]
		input := lineupInput(*ch)
		label := labels[keyFor(input.StationID, input.Number, input.CallSign)]
		if label.name == "" || label.conflict {
			continue
		}
		var escaped bytes.Buffer
		_ = xml.EscapeText(&escaped, []byte(label.name))
		names := []guide.DisplayName{{Name: escaped.String()}}
		for _, old := range ch.DisplayNames {
			// Keep the standard number/callsign string and all other aliases,
			// except a duplicate of the new first label.
			if !strings.EqualFold(html.UnescapeString(old.Name), label.name) {
				names = append(names, old)
			}
		}
		ch.DisplayNames = names
	}
	return &result
}
