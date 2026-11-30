package main

import (
	"strings"
	"testing"

	"github.com/daniel-widrick/GraceNoteScraper/guide"
)

func TestInitialGuideLogoOutputCapability(t *testing.T) {
	const direct = "https://zpmc.tmsimg.com/h3/NowShowing/123/station.png"
	g := &guide.TVGuide{Channels: []guide.Channel{
		{ID: "123", IconURL: direct},
		{ID: "456", IconURL: "https://raw.githubusercontent.com/tv-logo/tv-logos/main/local.png"},
		{ID: "456", IconURL: direct},
	}}
	rewriteGuideImageURLs(g, "http://localhost")
	_, logoAware := any(g.Channels[0]).(interface{ DirectStationLogo() string })
	if logoAware {
		if g.Channels[0].IconURL != direct {
			t.Fatal("valid fallback was proxied")
		}
	} else if !strings.HasPrefix(g.Channels[0].IconURL, "http://localhost/img?url=") {
		t.Fatal("standalone adapter changed legacy proxy behavior")
	}
	for _, i := range []int{1, 2} {
		if !strings.HasPrefix(g.Channels[i].IconURL, "http://localhost/img?url=") {
			t.Fatal("other image escaped the proxy", i)
		}
	}
}
