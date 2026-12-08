package compat

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

func TestCollectCopiesBeforeProtocol(t *testing.T) {
	cfg, err := config.Parse([]byte("repos:\n  sdk-go:\n    registry: tags\n    before_protocol: [sdk.profiles.v1, sdk.events.v1]\n"))
	if err != nil {
		t.Fatal(err)
	}
	g := ghtest.New(t)
	tagsQuery(g, "pug")
	sdkRepos(g)
	c := newTestCollector(t, g, cfg, nil)

	got, err := c.Collect(context.Background(), &Data{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sdk.profiles.v1", "sdk.events.v1"}; got.Format != Format || len(got.BeforeProtocol) != 1 || !slices.Equal(got.BeforeProtocol["sdk-go"], want) {
		t.Errorf("Collect = format %d, before_protocol %v; want format 1, sdk-go %v", got.Format, got.BeforeProtocol, want)
	}

	// A package name leo can't have meant fails before anything is read.
	cfg, err = config.Parse([]byte("repos:\n  sdk-go:\n    before_protocol: [sdk.events]\n"))
	if err != nil {
		t.Fatal(err)
	}
	c = newTestCollector(t, ghtest.New(t), cfg, nil)
	if _, err := c.Collect(context.Background(), &Data{}); err == nil || !strings.Contains(err.Error(), "sdk.events") {
		t.Errorf("Collect with before_protocol [sdk.events] = %v, want an error naming it", err)
	}
}

func TestCollectLooksAgainWhenAnEarlierServerShips(t *testing.T) {
	// The last run found no image for v0.0.65, so sdk-browser 0.1.8's first server was 0.0.66. The
	// image is there now, and v0.0.65 has 0.1.8's protos too.
	g := ghtest.New(t)
	tagsQuery(g, "pug", fakeTag{"v0.0.65", commitA, "2026-11-25T20:50:00Z"}, fakeTag{"v0.0.66", commitB, "2026-11-26T08:40:00Z"})
	sdkRepos(g, "sdk-browser")
	tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"})
	fileAt(g, "sdk-browser", "v0.1.8", "go.mod", "")
	pugCommitRoutes(g, "ahead")
	routes := imageRoutes(map[string]int{"0.0.65": 200})
	routes["GET /@pug-sh%2Fbrowser"] = npmBrowser(map[string]string{"0.1.8": "2026-11-26T10:05:00.000Z"})
	routes[getCommits] = bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil)
	c := newTestCollector(t, g, sdkConfig(t), routes)
	prev := &Data{
		Servers: []Server{
			{Version: "0.0.65", Time: at("2026-11-25T20:50:00Z")},
			{Version: "0.0.66", Time: at("2026-11-26T08:40:00Z"), Shipped: true},
		},
		SDKs: map[string][]Release{"sdk-browser": {{Version: "0.1.8", Time: at("2026-11-26T10:00:00Z"), Tagged: true, Published: true,
			BuiltFrom: &BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, FirstServer: "0.0.66", How: "source"}}}},
	}

	got, err := c.Collect(context.Background(), prev)
	if err != nil {
		t.Fatal(err)
	}
	if b := got.SDKs["sdk-browser"][0].BuiltFrom; b == nil || b.FirstServer != "0.0.65" {
		t.Errorf("sdk-browser 0.1.8 built_from = %+v, want first server 0.0.65", b)
	}
}

func TestCollectStartsWithAFreshCache(t *testing.T) {
	// An answer kept from an earlier collection was for other servers: v0.0.65 has shipped since.
	g := ghtest.New(t)
	tagsQuery(g, "pug", fakeTag{"v0.0.65", commitB, "2026-11-25T20:50:00Z"})
	fileAt(g, "pug", "v0.0.65", "protocol.json", "")
	g.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=v0.0.65", 404, notFound)
	sdkRepos(g, "sdk-browser")
	tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"})
	fileAt(g, "sdk-browser", "v0.1.8", "protocol.json", "")
	fileAt(g, "sdk-browser", "v0.1.8", "Makefile", makefile)
	fileAt(g, "sdk-browser", "v0.1.8", "go.mod", "")
	pugCommitRoutes(g, "ahead")
	routes := imageRoutes(map[string]int{"0.0.65": 200})
	routes["GET /@pug-sh%2Fbrowser"] = npmBrowser(map[string]string{"0.1.8": "2026-11-26T10:05:00.000Z"})
	routes[getCommits] = bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil)
	c := newTestCollector(t, g, sdkConfig(t), routes)
	c.builtFroms = map[string]*BuiltFrom{protoCommit: {ProtoCommit: protoCommit, PugCommit: pugCommit, How: "source"}}

	got, err := c.Collect(context.Background(), &Data{})
	if err != nil {
		t.Fatal(err)
	}
	if b := got.SDKs["sdk-browser"][0].BuiltFrom; b == nil || b.FirstServer != "0.0.65" {
		t.Errorf("sdk-browser 0.1.8 built_from = %+v, want first server 0.0.65", b)
	}
}
