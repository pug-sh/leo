package compat

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

// releaseLines renders releases one per line, so a whole list compares at once.
func releaseLines(releases []Release) []string {
	lines := make([]string, len(releases))
	for i, r := range releases {
		protocol, built := "nil", "nil"
		if r.Protocol != nil {
			protocol = string(r.Protocol)
		}
		if b := r.BuiltFrom; b != nil {
			built = fmt.Sprintf("%s/%s/%s/%s", b.ProtoCommit, b.PugCommit, b.FirstServer, b.How)
		}
		lines[i] = fmt.Sprintf("%s %s tagged=%v published=%v retracted=%v protocol=%s built_from=%s",
			r.Version, r.Time.UTC().Format(time.RFC3339), r.Tagged, r.Published, r.Retracted, protocol, built)
	}
	return lines
}

func checkReleases(t *testing.T, got map[string][]Release, repo string, want ...string) {
	t.Helper()
	if lines := releaseLines(got[repo]); !slices.Equal(lines, want) || len(got) != 1 {
		t.Errorf("sdks = %d repos, %s:\n%s\nwant %s:\n%s", len(got), repo, strings.Join(lines, "\n"), repo, strings.Join(want, "\n"))
	}
}

func sdkConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(`repos:
  sdk-browser: {registry: "npm:@pug-sh/browser"}
  sdk-flutter: {registry: "pub:pug_flutter"}
  sdk-go: {registry: tags}
`))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// sdkRepos has the fake GitHub list the org's repos: pug, and each of names as an SDK.
func sdkRepos(g *ghtest.Server, names ...string) {
	repos := []string{`{"name": "pug", "visibility": "public", "topics": ["go"]}`}
	for _, name := range names {
		repos = append(repos, `{"name": "`+name+`", "visibility": "public", "topics": ["pug-sdk"]}`)
	}
	g.REST("GET", "/orgs/pug-sh/repos", 200, "["+strings.Join(repos, ", ")+"]")
}

// fileAt has the fake GitHub serve a file of repo at ref, or a 404 for an empty content.
func fileAt(g *ghtest.Server, repo, ref, path, content string) {
	if content == "" {
		g.REST("GET", "/repos/pug-sh/"+repo+"/contents/"+path+"?ref="+ref, 404, notFound)
		return
	}
	g.REST("GET", "/repos/pug-sh/"+repo+"/contents/"+path+"?ref="+ref, 200, fileJSON(path, content))
}

// npmBrowser is npm's answer for @pug-sh/browser with versions, each published at its time.
func npmBrowser(versions map[string]string) route {
	var vs, times []string
	for v, t := range versions {
		vs = append(vs, fmt.Sprintf("%q: {}", v))
		times = append(times, fmt.Sprintf("%q: %q", v, t))
	}
	return route{status: 200, body: `{"versions": {` + strings.Join(vs, ", ") + `}, "time": {` + strings.Join(times, ", ") + `}}`}
}

const makefile = "PROTO_MODULE := buf.build/pugsh/pug\nPROTO_COMMIT := " + protoCommit + "\n"

// builtFrom0165 is sdk-browser 0.1.8's built_from: pugCommit, first in 0.0.65.
const builtFrom0165 = protoCommit + "/" + pugCommit + "/0.0.65/source"

func TestSDKsReadsTagsAndRegistry(t *testing.T) {
	g := ghtest.New(t)
	sdkRepos(g, "sdk-browser")
	tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"})
	fileAt(g, "sdk-browser", "v0.1.8", "protocol.json", "")
	fileAt(g, "sdk-browser", "v0.1.8", "Makefile", makefile)
	fileAt(g, "sdk-browser", "v0.1.8", "go.mod", "")
	pugCommitRoutes(g, "ahead")
	c := newTestCollector(t, g, sdkConfig(t), map[string]route{
		"GET /@pug-sh%2Fbrowser": npmBrowser(map[string]string{"0.1.8": "2026-11-26T10:05:00.000Z", "0.0.0-stage": "2026-11-20T10:00:00.000Z"}),
		getCommits:               bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil),
	})

	got, err := c.sdks(context.Background(), nil, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-browser",
		"0.1.8 2026-11-26T10:00:00Z tagged=true published=true retracted=false protocol=nil built_from="+builtFrom0165)
}

func TestSDKsUntaggedPublished(t *testing.T) {
	// No tag, so no Makefile, protocol.json or go.mod is read.
	g := ghtest.New(t)
	sdkRepos(g, "sdk-flutter")
	tagsQuery(g, "sdk-flutter")
	c := newTestCollector(t, g, sdkConfig(t), map[string]route{
		"GET /api/packages/pug_flutter": {status: 200, body: `{"versions": [{"version": "0.0.1", "published": "2026-07-06T11:45:29.000Z"}]}`},
	})

	got, err := c.sdks(context.Background(), nil, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-flutter",
		"0.0.1 2026-07-06T11:45:29Z tagged=false published=true retracted=false protocol=nil built_from=nil")
}

func TestSDKsUnpublishedTag(t *testing.T) {
	g := ghtest.New(t)
	sdkRepos(g, "sdk-flutter")
	tagsQuery(g, "sdk-flutter", fakeTag{"v0.1.0", commitA, "2026-11-26T10:00:00Z"})
	fileAt(g, "sdk-flutter", "v0.1.0", "protocol.json", "")
	fileAt(g, "sdk-flutter", "v0.1.0", "Makefile", makefile)
	fileAt(g, "sdk-flutter", "v0.1.0", "go.mod", "")
	pugCommitRoutes(g, "ahead")
	c := newTestCollector(t, g, sdkConfig(t), map[string]route{
		"GET /api/packages/pug_flutter": {status: 200, body: `{"versions": []}`},
		getCommits:                      bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil),
	})

	got, err := c.sdks(context.Background(), nil, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-flutter",
		"0.1.0 2026-11-26T10:00:00Z tagged=true published=false retracted=false protocol=nil built_from="+builtFrom0165)
}

func TestSDKsProtocolRelease(t *testing.T) {
	// The release carries protocol.json, so its Makefile isn't read: no route serves one.
	g := ghtest.New(t)
	sdkRepos(g, "sdk-go")
	tagsQuery(g, "sdk-go", fakeTag{"v0.2.0", commitA, "2026-12-16T10:00:00Z"})
	fileAt(g, "sdk-go", "v0.2.0", "protocol.json", "{\n  \"format\": 1,\n  \"requires\": {\"sdk.events.v1\": 1},\n  \"optional\": {}\n}\n")
	fileAt(g, "sdk-go", "v0.2.0", "go.mod", "module github.com/pug-sh/sdk-go\n\ngo 1.24\n")
	c := newTestCollector(t, g, sdkConfig(t), nil)

	got, err := c.sdks(context.Background(), nil, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-go",
		`0.2.0 2026-12-16T10:00:00Z tagged=true published=true retracted=false protocol={"format":1,"requires":{"sdk.events.v1":1},"optional":{}} built_from=nil`)
}

func TestSDKsRejectsNewerProtocolFormat(t *testing.T) {
	g := ghtest.New(t)
	sdkRepos(g, "sdk-go")
	tagsQuery(g, "sdk-go", fakeTag{"v0.2.0", commitA, "2026-12-16T10:00:00Z"})
	fileAt(g, "sdk-go", "v0.2.0", "protocol.json", `{"format": 2, "requires": {}}`)
	fileAt(g, "sdk-go", "v0.2.0", "go.mod", "module github.com/pug-sh/sdk-go\n")
	c := newTestCollector(t, g, sdkConfig(t), nil)

	if got, err := c.sdks(context.Background(), nil, shipped()); err == nil || !strings.Contains(err.Error(), "format 2") {
		t.Errorf("sdks with a protocol.json of format 2 = %v, %v; want an error naming it", got, err)
	}
}

func TestSDKsRetracted(t *testing.T) {
	g := ghtest.New(t)
	sdkRepos(g, "sdk-go")
	tagsQuery(g, "sdk-go", fakeTag{"v0.1.0", commitA, "2026-11-26T10:00:00Z"}, fakeTag{"v0.1.1", commitB, "2026-11-27T10:00:00Z"})
	for _, tag := range []string{"v0.1.0", "v0.1.1"} {
		fileAt(g, "sdk-go", tag, "protocol.json", "")
		fileAt(g, "sdk-go", tag, "Makefile", makefile)
	}
	fileAt(g, "sdk-go", "v0.1.1", "go.mod", "module github.com/pug-sh/sdk-go\n\ngo 1.24\n\n// Sent events to a path no server serves.\nretract v0.1.0\n")
	pugCommitRoutes(g, "ahead")
	c := newTestCollector(t, g, sdkConfig(t), map[string]route{
		getCommits: bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil),
	})

	got, err := c.sdks(context.Background(), nil, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-go",
		"0.1.0 2026-11-26T10:00:00Z tagged=true published=true retracted=true protocol=nil built_from="+builtFrom0165,
		"0.1.1 2026-11-27T10:00:00Z tagged=true published=true retracted=false protocol=nil built_from="+builtFrom0165)
}

func TestSDKsNeedRegistry(t *testing.T) {
	// sdk-rust is tagged, and leo.yaml doesn't say where people install it. Nothing else is read.
	g := ghtest.New(t)
	sdkRepos(g, "sdk-rust")
	tagsQuery(g, "sdk-rust", fakeTag{"v0.1.0", commitA, "2026-12-20T10:00:00Z"})
	c := newTestCollector(t, g, sdkConfig(t), nil)

	if got, err := c.sdks(context.Background(), nil, shipped()); err == nil || !strings.Contains(err.Error(), "sdk-rust") {
		t.Errorf("sdks of a tagged SDK without a registry = %v, %v; want an error naming sdk-rust", got, err)
	}
}

func TestSDKsIncremental(t *testing.T) {
	// prev has both releases, so only the tags, npm and the newest tag's go.mod are read. 0.1.9
	// wasn't on npm yet; now it is.
	g := ghtest.New(t)
	sdkRepos(g, "sdk-browser")
	tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"}, fakeTag{"v0.1.9", commitB, "2026-11-30T10:00:00Z"})
	fileAt(g, "sdk-browser", "v0.1.9", "go.mod", "")
	c := newTestCollector(t, g, sdkConfig(t), map[string]route{
		"GET /@pug-sh%2Fbrowser": npmBrowser(map[string]string{"0.1.8": "2026-11-26T10:05:00.000Z", "0.1.9": "2026-11-30T10:46:12.000Z"}),
	})
	built := &BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, FirstServer: "0.0.65", How: "source"}
	prev := map[string][]Release{"sdk-browser": {
		{Version: "0.1.8", Time: at("2026-11-26T10:00:00Z"), Tagged: true, Published: true, BuiltFrom: built},
		{Version: "0.1.9", Time: at("2026-11-30T10:00:00Z"), Tagged: true, BuiltFrom: built},
	}}

	got, err := c.sdks(context.Background(), prev, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-browser",
		"0.1.8 2026-11-26T10:00:00Z tagged=true published=true retracted=false protocol=nil built_from="+builtFrom0165,
		"0.1.9 2026-11-30T10:00:00Z tagged=true published=true retracted=false protocol=nil built_from="+builtFrom0165)
}

func TestSDKsResolvesWaitingFirstServer(t *testing.T) {
	// 0.1.8 waited for a server with its protos; v0.0.65 has shipped since, and contains them.
	g := ghtest.New(t)
	sdkRepos(g, "sdk-browser")
	tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"})
	fileAt(g, "sdk-browser", "v0.1.8", "go.mod", "")
	pugCommitRoutes(g, "ahead")
	c := newTestCollector(t, g, sdkConfig(t), map[string]route{
		"GET /@pug-sh%2Fbrowser": npmBrowser(map[string]string{"0.1.8": "2026-11-26T10:05:00.000Z"}),
		getCommits:               bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil),
	})
	prev := map[string][]Release{"sdk-browser": {{Version: "0.1.8", Time: at("2026-11-26T10:00:00Z"), Tagged: true, Published: true,
		BuiltFrom: &BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, How: "source"}}}}
	c.shippedSince = "0.0.65"

	got, err := c.sdks(context.Background(), prev, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-browser",
		"0.1.8 2026-11-26T10:00:00Z tagged=true published=true retracted=false protocol=nil built_from="+builtFrom0165)
}

func TestSDKsLeavesAWaitingReleaseUntilAServerShips(t *testing.T) {
	// 0.1.8 waits for a server with its protos, and none has shipped since: only a server that
	// ships can be its first, so neither Buf nor a compare of pug's tags is asked again.
	g := ghtest.New(t)
	sdkRepos(g, "sdk-browser")
	tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"})
	fileAt(g, "sdk-browser", "v0.1.8", "go.mod", "")
	c := newTestCollector(t, g, sdkConfig(t), map[string]route{
		"GET /@pug-sh%2Fbrowser": npmBrowser(map[string]string{"0.1.8": "2026-11-26T10:05:00.000Z"}),
	})
	prev := map[string][]Release{"sdk-browser": {{Version: "0.1.8", Time: at("2026-11-26T10:00:00Z"), Tagged: true, Published: true,
		BuiltFrom: &BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, How: "source"}}}}

	got, err := c.sdks(context.Background(), prev, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-browser",
		"0.1.8 2026-11-26T10:00:00Z tagged=true published=true retracted=false protocol=nil built_from="+protoCommit+"/"+pugCommit+"//source")
}

func TestSDKsReadsATagThatCameAfterItsVersion(t *testing.T) {
	// The last run found 0.1.9 on npm before v0.1.9 was tagged. Now the tag is there, so it's read
	// as a new tag would be: its time replaces the publish time, and its protocol.json is read.
	// npm doesn't list 0.1.9 anymore, but it was published, so it stays so.
	g := ghtest.New(t)
	sdkRepos(g, "sdk-browser")
	tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"}, fakeTag{"v0.1.9", commitB, "2026-11-30T10:00:00Z"})
	fileAt(g, "sdk-browser", "v0.1.9", "protocol.json", `{"format": 1}`)
	fileAt(g, "sdk-browser", "v0.1.9", "go.mod", "")
	c := newTestCollector(t, g, sdkConfig(t), map[string]route{
		"GET /@pug-sh%2Fbrowser": npmBrowser(map[string]string{"0.1.8": "2026-11-26T10:05:00.000Z"}),
	})
	prev := map[string][]Release{"sdk-browser": {
		{Version: "0.1.8", Time: at("2026-11-26T10:00:00Z"), Tagged: true, Published: true, Protocol: jsontext.Value(`{"format":1}`)},
		{Version: "0.1.9", Time: at("2026-11-30T09:50:00Z"), Published: true},
	}}

	got, err := c.sdks(context.Background(), prev, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-browser",
		`0.1.8 2026-11-26T10:00:00Z tagged=true published=true retracted=false protocol={"format":1} built_from=nil`,
		`0.1.9 2026-11-30T10:00:00Z tagged=true published=true retracted=false protocol={"format":1} built_from=nil`)
}

func TestSDKsFailsWhenTheRegistryListsNoRelease(t *testing.T) {
	// npm answers 404 for a package it doesn't have, which reads as nothing published yet. Once
	// the data has a release published there, either leo.yaml names the wrong package, and every
	// new release would read as unpublished without a word, or every release was taken off npm.
	// Leo can't tell which, so it fails, and the error names both.
	for name, npm := range map[string]route{
		"answers 404":        {status: 404, body: `{"error": "Not found"}`},
		"lists no version":   npmBrowser(map[string]string{}),
		"lists a prerelease": npmBrowser(map[string]string{"0.0.0-stage": "2026-11-20T10:00:00.000Z"}),
	} {
		g := ghtest.New(t)
		sdkRepos(g, "sdk-browser")
		tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"})
		fileAt(g, "sdk-browser", "v0.1.8", "go.mod", "")
		c := newTestCollector(t, g, sdkConfig(t), map[string]route{"GET /@pug-sh%2Fbrowser": npm})
		prev := map[string][]Release{"sdk-browser": {{Version: "0.1.8", Time: at("2026-11-26T10:00:00Z"), Tagged: true, Published: true, Protocol: jsontext.Value(`{"format":1}`)}}}

		got, err := c.sdks(context.Background(), prev, shipped())
		if err == nil || !strings.Contains(err.Error(), "npm:@pug-sh/browser") || !strings.Contains(err.Error(), "leo.yaml") ||
			!strings.Contains(err.Error(), "every release was taken off it") {
			t.Errorf("sdks when npm %s, with 0.1.8 published = %v, %v; want an error naming npm:@pug-sh/browser and both causes", name, got, err)
		}
	}
}

func TestSDKsNeedProtoCommit(t *testing.T) {
	// A tag without protocol.json is placed by the proto commit its Makefile pins; without one,
	// leo can't say which server it needs.
	g := ghtest.New(t)
	sdkRepos(g, "sdk-browser")
	tagsQuery(g, "sdk-browser", fakeTag{"v0.1.8", commitA, "2026-11-26T10:00:00Z"})
	fileAt(g, "sdk-browser", "v0.1.8", "protocol.json", "")
	fileAt(g, "sdk-browser", "v0.1.8", "Makefile", "PROTO_MODULE := buf.build/pugsh/pug\n")
	c := newTestCollector(t, g, sdkConfig(t), map[string]route{
		"GET /@pug-sh%2Fbrowser": npmBrowser(map[string]string{"0.1.8": "2026-11-26T10:05:00.000Z"}),
	})

	if got, err := c.sdks(context.Background(), nil, shipped()); err == nil || !strings.Contains(err.Error(), "PROTO_COMMIT") {
		t.Errorf("sdks of a tag whose Makefile pins no proto commit = %v, %v; want an error naming PROTO_COMMIT", got, err)
	}
}

func TestSDKsReadsBareTags(t *testing.T) {
	// Some SDKs tag releases without a v, as sdk-ios's 0.1.1 is. Each file is read at the tag as
	// it's named, and go.mod's retractions, which name versions with a v, still match.
	g := ghtest.New(t)
	sdkRepos(g, "sdk-go")
	tagsQuery(g, "sdk-go", fakeTag{"0.2.0", commitA, "2026-12-15T10:00:00Z"}, fakeTag{"0.3.0", commitB, "2026-12-16T10:00:00Z"})
	fileAt(g, "sdk-go", "0.2.0", "protocol.json", `{"format": 1}`)
	fileAt(g, "sdk-go", "0.3.0", "protocol.json", `{"format": 1}`)
	fileAt(g, "sdk-go", "0.3.0", "go.mod", "module github.com/pug-sh/sdk-go\n\nretract v0.2.0\n")
	c := newTestCollector(t, g, sdkConfig(t), nil)

	got, err := c.sdks(context.Background(), nil, shipped())
	if err != nil {
		t.Fatal(err)
	}
	checkReleases(t, got, "sdk-go",
		`0.2.0 2026-12-15T10:00:00Z tagged=true published=true retracted=true protocol={"format":1} built_from=nil`,
		`0.3.0 2026-12-16T10:00:00Z tagged=true published=true retracted=false protocol={"format":1} built_from=nil`)
}
