package lineuparr

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func ExportFromDraft(draft *Draft) ExportFile {
	return exportForChannels(draft, shareCollapsedPlacementRules(draft.Channels))
}

// ExportCustomizedDraft is for user-requested LineupARR files only. Internal
// matching and automatic canonical-name proofs use ExportFromDraft instead.
func ExportCustomizedDraft(draft *Draft) ExportFile {
	return exportForChannels(draft, exportDisplayChannels(shareCollapsedPlacementRules(draft.Channels)))
}

func exportForChannels(draft *Draft, channels []DraftChannel) ExportFile {
	categories := make(map[string][]ExportChannel)
	for _, channel := range channels {
		if !channel.Included {
			continue
		}
		category := cleanCategory(channel.Category)
		if category == "" {
			category = uncategorized
		}
		categories[category] = append(categories[category], ExportChannel{
			ChannelID:       channel.ID,
			Name:            channel.Name,
			Number:          exportNumber(channel.Number),
			Aliases:         append([]string(nil), channel.Aliases...),
			ExcludedAliases: literalExcludedAliases(channel.ExcludedAliases),
			EPGIDs:          append([]string(nil), channel.EPGIDs...),
		})
	}
	for category := range categories {
		sort.SliceStable(categories[category], func(i, j int) bool {
			left := fmt.Sprint(categories[category][i].Number)
			right := fmt.Sprint(categories[category][j].Number)
			return numberLess(left, right)
		})
	}

	orderCollapsedPlacementRows(categories, channels)
	sourceNames := make([]string, 0, len(draft.Sources))
	for _, source := range draft.Sources {
		if source.ID == "gracenote" || source.Matched > 0 {
			sourceNames = append(sourceNames, source.Label)
		}
	}
	notes := "Use Lineuparr's Exact match sensitivity with this generated file. Confirmed Dispatcharr name groups below 95% are exported as aliases; distinct denied full names with independent name scores at 95% or above are exported as literal escaped excluded_aliases. Exclusions require Lineuparr PR #26 commit c766a6bb582ca8ef28ae9548d83af1e61f6cde5d or a verified compatible successor; published beta.4 does not support this contract. All channels were retained by default. Channel exclusions and duplicate-SD removals reflect explicit builder choices."
	if draft.SupplementalDecisionCount > 0 {
		notes += " Supplemental decisions are separate: confirmed full raw names become aliases and reviewed denied literal names may be excluded without a primary score. Saved name effects are validated automatically in the background; pending, stale or unresolved effects remain advisory. Identical names cannot split account outcomes, and future inventory is not protected."
	}
	return ExportFile{
		Package:     draft.Package,
		Date:        time.Now().UTC().Format("2006-01-02"),
		Description: fmt.Sprintf("Lineuparr-compatible export for the active %s Gracenote lineup.", draft.ProviderName),
		Source:      strings.Join(sourceNames, "; "),
		Notes:       notes,
		Categories:  categories,
	}
}

// Escape consumer pattern syntax exactly once at the export boundary. Drafts
// and persisted decisions remain raw names; encoding/json handles JSON escaping.
func literalExcludedAliases(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	result := make([]string, len(names))
	for i, name := range names {
		name = strings.ReplaceAll(name, `\`, `\\`)
		result[i] = strings.ReplaceAll(name, "*", `\*`)
	}
	return result
}

func ExportFilename(draft *Draft) string {
	country := strings.ToUpper(strings.TrimSpace(draft.CountryCode))
	if country == "" {
		country = "XX"
	}
	provider := filenameSlug(draft.ProviderName)
	if provider == "" {
		provider = "Gracenote"
	}
	postal := filenameSlug(draft.PostalCode)
	if postal != "" {
		provider += "-" + postal
	}
	return country + "_" + provider + "_lineup.json"
}

func ExportFilenameForSource(country, provider, postal string) string {
	return ExportFilename(&Draft{CountryCode: countryAlpha2(country), ProviderName: provider, PostalCode: postal})
}

func exportNumber(value string) any {
	value = strings.TrimSpace(value)
	if integer, err := strconv.ParseInt(value, 10, 64); err == nil {
		return integer
	}
	if decimal, err := strconv.ParseFloat(value, 64); err == nil {
		return decimal
	}
	return value
}

func filenameSlug(value string) string {
	var builder strings.Builder
	lastDash := false
	for _, r := range strings.TrimSpace(value) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			builder.WriteRune(r)
			lastDash = false
		case !lastDash:
			builder.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(builder.String(), "-")
}
