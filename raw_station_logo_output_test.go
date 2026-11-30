package main

import (
	"strings"
	"testing"

	"github.com/daniel-widrick/GraceNoteScraper/guide"
)

func TestRawLineupLogoOutputCapability(t *testing.T) {
	const direct = "https://zpmc.tmsimg.com/h3/NowShowing/123/station.png"
	const other = "https://raw.githubusercontent.com/tv-logo/tv-logos/main/logo.png"
	g := &guide.TVGuide{
		Channels: []guide.Channel{{ID: "123", IconURL: direct}, {ID: "125"}},
		Lineup:   []guide.LineupPosition{{StationID: "123", LogoURL: other}, {StationID: "124", LogoURL: direct}, {StationID: "125", LogoURL: other}},
	}
	prepareRawLineupLogos(g, "http://localhost")
	_, logoAware := any(g.Lineup[0]).(interface{ DirectStationLogo() string })
	if logoAware {
		if g.Lineup[0].LogoURL != direct {
			t.Fatal("valid fallback was proxied")
		}
		if g.Lineup[2].LogoURL != "" {
			t.Fatal("deliberate blank was lost")
		}
	} else if !strings.HasPrefix(g.Lineup[0].LogoURL, "http://localhost/img?url=") || !strings.HasPrefix(g.Lineup[2].LogoURL, "http://localhost/img?url=") {
		t.Fatal("standalone adapter changed legacy proxy behavior")
	}
	if !strings.HasPrefix(g.Lineup[1].LogoURL, "http://localhost/img?url=") {
		t.Fatal("cross-station thumbnail bypassed proxy")
	}
}
