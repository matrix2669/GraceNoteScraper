package lineuparr

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

func cleanCustomChannelName(value string) (string, error) {
	if !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return "", errors.New("channel name must be plain text on one line")
	}
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > 255 {
		return "", errors.New("channel name must be at most 255 characters")
	}
	return value, nil
}

func customNameKey(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

// Put other included rows' old names and proposed edits on reserve. This
// intentionally disallows conflicting swaps: the consumer pools aliases by name
// across groups and keys existing DB records by display name and group.
func NewChannelNameIdentity(stationID, placementID, number, callSign string) ChannelNameIdentity {
	station, number, callSign := NormalizeStationPlacement(stationID, number, callSign)
	return ChannelNameIdentity{station, strings.TrimSpace(placementID), number, callSign}
}

func (c DraftChannel) NameIdentity() ChannelNameIdentity {
	return NewChannelNameIdentity(c.StationID, c.PlacementID, c.Number, c.CallSign)
}

// Shared groups already map to one downstream channel. An individual choice
// must not split them or detach inherited stream rules from either position.
func sharedCustomNameGroups(channels []DraftChannel) map[string]bool {
	type key struct{ category, name string }
	groups := make(map[key][]string)
	for _, c := range channels {
		if !c.Included {
			continue
		}
		category := cleanCategory(c.Category)
		if category == "" {
			category = uncategorized
		}
		k := key{category, c.Name}
		groups[k] = append(groups[k], c.ID)
	}
	shared := make(map[string]bool)
	for _, ids := range groups {
		if len(ids) > 1 {
			for _, id := range ids {
				shared[id] = true
			}
		}
	}
	return shared
}

// ProjectCustomNames decorates an editor/export copy after matching and
// canonical name validation are complete. The raw scoring draft stays intact.
func (s *Service) ProjectCustomNames(draft *Draft, fingerprint string) error {
	s.store.mu.RLock()
	for i := range draft.Channels {
		ch := &draft.Channels[i]
		ch.CustomName = ""
		if s.store.state.CustomNameSourceFingerprint == fingerprint {
			if name, ok := s.store.state.CustomNames[ch.ID]; ok && name.Identity == ch.NameIdentity() {
				ch.CustomName = name.Name
			}
		}
	}
	s.store.mu.RUnlock()
	return attachCustomNameSignatures(draft)
}

func attachCustomNameSignatures(draft *Draft) error {
	shared, conflicts := sharedCustomNameGroups(draft.Channels), customNameConflicts(draft.Channels)
	customized := false
	for i := range draft.Channels {
		c := &draft.Channels[i]
		c.CustomNameShared, c.CustomNameConflict = shared[c.ID], conflicts[c.ID]
		customized = customized || c.CustomName != ""
	}
	if !customized {
		return nil
	}
	draft.CustomizationSignature = customizationSignature(draft.Channels)
	signatures, err := SignExport(ExportCustomizedDraft(draft))
	if err != nil {
		return err
	}
	draft.ExportSignatures = signatures
	return nil
}

func customNameConflicts(channels []DraftChannel) map[string]bool {
	base := map[string]map[string]bool{}
	custom := map[string]map[string]bool{}
	for _, ch := range channels {
		if !ch.Included {
			continue
		}
		key := customNameKey(ch.Name)
		if base[key] == nil {
			base[key] = map[string]bool{}
		}
		base[key][ch.ID] = true
		if key = customNameKey(ch.CustomName); key != "" {
			if custom[key] == nil {
				custom[key] = map[string]bool{}
			}
			custom[key][ch.ID] = true
		}
	}
	conflicts := make(map[string]bool)
	shared := sharedCustomNameGroups(channels)
	for _, ch := range channels {
		key := customNameKey(ch.CustomName)
		if key == "" || ch.CustomName == ch.Name {
			continue
		}
		if shared[ch.ID] {
			conflicts[ch.ID] = true
			continue
		}
		for id := range base[key] {
			if id != ch.ID {
				conflicts[ch.ID] = true
			}
		}
		for id := range custom[key] {
			if id != ch.ID {
				conflicts[ch.ID] = true
			}
		}
	}
	return conflicts
}

func ValidateCustomChannelName(draft *Draft, channelID, proposed string) error {
	name, err := cleanCustomChannelName(proposed)
	if err != nil {
		return err
	}
	channels := append([]DraftChannel(nil), draft.Channels...)
	for i := range channels {
		if channels[i].ID == channelID {
			if name != "" && name != channels[i].Name && sharedCustomNameGroups(channels)[channelID] {
				return errors.New("this channel shares the same export name and group with another channel; resolve the duplicate before renaming")
			}
			channels[i].CustomName = name
			if customNameConflicts(channels)[channelID] {
				return errors.New("another lineup channel already uses that name")
			}
			return nil
		}
	}
	return errors.New("channel does not belong to the current lineup")
}

// Work on a separate export copy. The canonical identity used by matching,
// saved decisions, display evidence and XMLTV is not changed.
func exportDisplayChannels(draft []DraftChannel) []DraftChannel {
	conflicts := customNameConflicts(draft)
	channels := append([]DraftChannel(nil), draft...)
	for i := range channels {
		ch := &channels[i]
		if ch.CustomName == "" || ch.CustomName == ch.Name || conflicts[ch.ID] {
			continue
		}
		if ch.Name != "" && !containsFold(ch.Aliases, ch.Name) {
			ch.Aliases = append(append([]string(nil), ch.Aliases...), ch.Name)
		}
		ch.Name = ch.CustomName
	}
	return channels
}
