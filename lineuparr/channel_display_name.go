package lineuparr

import (
	"regexp"
	"strings"
)

// ResolveReviewDisplayName reports whether the editor label has descriptive
// evidence. Bare affiliate and generated fallbacks remain useful in the editor,
// but must not replace the legacy guide label.
func ResolveReviewDisplayName(c DraftChannel) (string, bool) {
	normalize := func(value string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, strings.ToLower(value))
	}
	rejected := map[string]bool{}
	for _, value := range []string{c.CallSign, c.StationID, c.PlacementID, c.Number, c.Number + " " + c.CallSign} {
		if key := normalize(value); key != "" {
			rejected[key] = true
		}
	}
	valid := func(value string) bool {
		value = strings.TrimSpace(value)
		if value == "" || rejected[normalize(value)] {
			return false
		}
		return strings.Trim(value, "0123456789") != ""
	}
	// These descriptors have already passed exact-station/current-call and
	// suppression gates in the immutable builder projection. They are review
	// labels only, never aliases or downstream identity proof.
	for _, e := range c.SupplementalEvidence {
		if e.RootStationID == c.StationID && valid(e.Value) {
			if valid(e.PresentationName) {
				return strings.TrimSpace(e.PresentationName), true
			}
			return strings.TrimSpace(e.Value), true
		}
	}
	family := ""
	for _, e := range c.ServiceEvidence {
		if e.RootStationID != c.StationID || e.ServiceFamily == "" || e.SourceID == "" || e.SourceRowID == "" || e.SourceRevision == "" {
			continue
		}
		active := false
		for _, a := range c.AliasEvidence {
			if a.Value == e.Value {
				for _, source := range a.Sources {
					active = active || source == e.SourceID
				}
			}
		}
		if active {
			if family != "" && !strings.EqualFold(family, e.ServiceFamily) {
				family = ""
				break
			}
			family = e.ServiceFamily
		}
	}
	if family != "" && valid(family) {
		return family, true
	}
	if valid(c.Name) && !strings.HasPrefix(strings.ToLower(c.NameSource), "dispatcharr") {
		return strings.TrimSpace(c.Name), c.NameMethod != "safe affiliate name" && c.NameMethod != "generated fallback"
	}
	best, score := "", 0
	for _, a := range c.AliasEvidence {
		methods := strings.ToLower(strings.Join(a.Methods, " "))
		if strings.Contains(methods, "historical") || strings.Contains(methods, "position id") || strings.Contains(methods, "event callsign") {
			continue
		}
		external := false
		for _, source := range a.Sources {
			source = strings.ToLower(strings.TrimSpace(source))
			external = external || source != "" && source != "gracenote" && !strings.HasPrefix(source, "dispatcharr")
		}
		if !external || !valid(a.Value) {
			continue
		}
		weight := 1
		// Typed exact-ID descriptions outrank untyped provider names; retain stable
		// source order among peers rather than choosing an arbitrary longest alias.
		if strings.Contains(methods, "exact") && strings.Contains(methods, "station id") {
			weight = 3
		}
		for _, e := range c.ServiceEvidence {
			if e.RootStationID == c.StationID && e.Value == a.Value && e.BindingKind == "station-id-catalog-v1" {
				weight = 3
			}
		}
		if weight > score {
			best, score = strings.TrimSpace(a.Value), weight
		}
	}
	if best != "" {
		return best, true
	}
	if valid(c.Affiliate) {
		return strings.TrimSpace(c.Affiliate), false
	}
	return c.Name, false
}

var (
	delimitedEastName   = regexp.MustCompile(`(?i)\s+(?:[-–—]\s*East|\(East\))\s*$`)
	anyDirectionalName  = regexp.MustCompile(`(?i)\b(east|west|eastern|western|pacific)\b`)
	westDirectionalName = regexp.MustCompile(`(?i)\b(pacific|west|western)\b`)
)

func defaultExportLabel(c DraftChannel) string {
	name, descriptive := ResolveReviewDisplayName(c)
	if !descriptive {
		return c.Name
	}
	suffix := " (" + strings.TrimSpace(c.CallSign) + ")"
	if c.CallSign != "" && len(name) > len(suffix) && strings.EqualFold(name[len(name)-len(suffix):], suffix) {
		name = strings.TrimSpace(name[:len(name)-len(suffix)])
	}
	region := ""
	for _, e := range c.ServiceEvidence {
		if e.RootStationID != c.StationID || e.ServiceFamily == "" || e.SourceID == "" || e.SourceRowID == "" || e.SourceRevision == "" {
			continue
		}
		feed := strings.ToLower(e.Feed)
		if feed != "east" && feed != "west" && feed != "pacific" {
			continue
		}
		active := false
		for _, a := range c.AliasEvidence {
			if a.Value == e.Value {
				for _, source := range a.Sources {
					active = active || source == e.SourceID
				}
			}
		}
		if !active {
			continue
		}
		if region != "" && region != feed {
			region = "conflicting"
			break
		}
		region = feed
	}
	if region == "" || region == "east" {
		name = strings.TrimSpace(delimitedEastName.ReplaceAllString(name, ""))
	}
	if region == "west" && !anyDirectionalName.MatchString(name) {
		name += " West"
	}
	if region == "pacific" && !westDirectionalName.MatchString(name) {
		name += " Pacific"
	}
	if cleaned, err := cleanCustomChannelName(name); err == nil && cleaned != "" {
		return cleaned
	}
	return c.Name
}
