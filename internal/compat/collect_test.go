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

func TestCollectAgainChangesNothing(t *testing.T) {
	// A second collection on the first's data, with nothing new in the sources, writes the same
	// bytes and lists no change, so leo docs's pull request doesn't churn. The sources have one of
	// each kind of release: shipped servers, an unshipped one with captures, one whose capture
	// directory is empty, a release from before protocol.json with its first server, versions
	// published without a tag, a tag not published yet, and a retraction.
	cfg, err := config.Parse([]byte(`repos:
  sdk-browser: {registry: "npm:@pug-sh/browser", before_protocol: [sdk.events.v1]}
  sdk-flutter: {registry: "pub:pug_flutter"}
  sdk-go: {registry: tags}
`))
	if err != nil {
		t.Fatal(err)
	}
	g := ghtest.New(t)
	tagsQuery(g, "pug",
		fakeTag{"v0.0.64", commitA, "2026-11-24T10:00:00Z"},
		fakeTag{"v0.0.65", commitA, "2026-11-25T20:50:00Z"},
		fakeTag{"v0.0.66", commitA, "2026-11-26T08:40:00Z"},
		fakeTag{"v0.0.72", commitB, "2026-12-01T10:00:00Z"})
	for _, tag := range []string{"v0.0.64", "v0.0.65", "v0.0.66"} {
		fileAt(g, "pug", tag, "protocol.json", "")
	}
	fileAt(g, "pug", "v0.0.64", "testdata", "")
	fileAt(g, "pug", "v0.0.65", "testdata", "")
	g.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=v0.0.66", 200, `[{"type": "dir", "path": "testdata/sdk-captures", "sha": "caps66"}]`)
	g.REST("GET", "/repos/pug-sh/pug/git/trees/caps66?recursive=1", 200, treeJSON("README.md"))
	v72(g, v72Captures...)
	sdkRepos(g, "sdk-browser", "sdk-flutter", "sdk-go")
	tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"})
	fileAt(g, "sdk-browser", "v0.1.8", "protocol.json", "")
	fileAt(g, "sdk-browser", "v0.1.8", "Makefile", makefile)
	fileAt(g, "sdk-browser", "v0.1.8", "go.mod", "")
	pugCommitRoutes(g, "ahead")
	tagsQuery(g, "sdk-flutter", fakeTag{"v0.1.0", commitA, "2026-12-02T10:00:00Z"})
	fileAt(g, "sdk-flutter", "v0.1.0", "protocol.json", `{"format": 1, "requires": {"sdk.events.v1": 1}}`)
	fileAt(g, "sdk-flutter", "v0.1.0", "go.mod", "")
	tagsQuery(g, "sdk-go", fakeTag{"v0.1.0", commitA, "2026-12-03T10:00:00Z"}, fakeTag{"v0.1.1", commitB, "2026-12-04T10:00:00Z"})
	fileAt(g, "sdk-go", "v0.1.0", "protocol.json", `{"format": 1}`)
	fileAt(g, "sdk-go", "v0.1.1", "protocol.json", `{"format": 1}`)
	fileAt(g, "sdk-go", "v0.1.1", "go.mod", "module github.com/pug-sh/sdk-go\n\nretract v0.1.0\n")
	routes := imageRoutes(map[string]int{"0.0.64": 200, "0.0.65": 200, "0.0.66": 200, "0.0.72": 404})
	routes["GET /@pug-sh%2Fbrowser"] = npmBrowser(map[string]string{"0.1.8": "2026-11-26T10:05:00.000Z", "0.1.9": "2026-11-30T10:00:00.000Z"})
	routes["GET /api/packages/pug_flutter"] = route{status: 200, body: `{"versions": [{"version": "0.0.1", "published": "2026-09-01T10:00:00.000Z"}]}`}
	routes[getCommits] = bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil)
	c := newTestCollector(t, g, cfg, routes)

	first, err := c.Collect(context.Background(), &Data{})
	if err != nil {
		t.Fatal(err)
	}
	written, err := first.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"tested": []`, `"first_server": "0.0.65"`, `"retracted": true`, `"version": "0.1.9"`, `"version": "0.0.1"`} {
		if !strings.Contains(string(written), want) {
			t.Fatalf("the first collection lacks %s, which this test needs:\n%s", want, written)
		}
	}
	read, err := Parse(written)
	if err != nil {
		t.Fatal(err)
	}
	again, err := c.Collect(context.Background(), read)
	if err != nil {
		t.Fatal(err)
	}
	if rewritten, err := again.Marshal(); err != nil || string(rewritten) != string(written) {
		t.Errorf("the second collection writes, %v:\n%s\nwant, as the first:\n%s", err, rewritten, written)
	}
	if changes := Changes(read, again); len(changes) > 0 {
		t.Errorf("Changes from the first collection to the second = %q, want none", changes)
	}
}
