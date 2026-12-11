package compat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pug-sh/leo/internal/gh/ghtest"
)

const (
	commitA = "1111111111111111111111111111111111111111"
	commitB = "2222222222222222222222222222222222222222"
)

// serverLines renders servers one per line, so a whole list compares at once. A nil protocol or
// capture list shows as nil, apart from an empty one.
func serverLines(servers []Server) []string {
	lines := make([]string, len(servers))
	for i, s := range servers {
		protocol, tested := "nil", "nil"
		if s.Protocol != nil {
			protocol = string(s.Protocol)
		}
		if s.Tested != nil {
			tested = "[" + strings.Join(s.Tested, " ") + "]"
		}
		lines[i] = fmt.Sprintf("%s %s shipped=%v protocol=%s tested=%s", s.Version, s.Time.UTC().Format(time.RFC3339), s.Shipped, protocol, tested)
	}
	return lines
}

// v72Captures is a capture directory as the release check keeps it: three SDKs' captures, and
// react-native's, which names the android and ios captures it bundles.
var v72Captures = []string{
	"sdk-android/", "sdk-android/0.4.0/", "sdk-android/0.4.0/events.json",
	"sdk-go/", "sdk-go/0.1.0/", "sdk-go/0.1.0/events.json",
	"sdk-ios/", "sdk-ios/0.3.0/", "sdk-ios/0.3.0/events.json",
	"sdk-react-native/", "sdk-react-native/0.2.0/", "sdk-react-native/0.2.0/bundles.json",
}

// v72 has the fake GitHub serve v0.0.72's protocol.json, as pug writes it with a package a line,
// and a capture directory listing paths.
func v72(g *ghtest.Server, paths ...string) {
	g.REST("GET", "/repos/pug-sh/pug/contents/protocol.json?ref=v0.0.72", 200, fileJSON("protocol.json",
		"{\"format\": 1, \"unserved\": [\"sdk.devices.v1\"], \"packages\": {\n"+
			"\"sdk.events.v1\": {\"minor\": 1, \"status\": \"served\", \"digest\": \"sha256:x\"}\n}}\n"))
	g.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=v0.0.72", 200, `[{"type": "dir", "path": "testdata/sdk-captures", "sha": "caps"}]`)
	g.REST("GET", "/repos/pug-sh/pug/git/trees/caps?recursive=1", 200, treeJSON(paths...))
	g.REST("GET", "/repos/pug-sh/pug/git/blobs/"+blobSHA("sdk-react-native/0.2.0/bundles.json"), 200, `{"sdk-android": "0.4.0", "sdk-ios": "0.3.0"}`)
}

const v72Protocol = `{"format":1,"unserved":["sdk.devices.v1"],"packages":{"sdk.events.v1":{"minor":1,"status":"served","digest":"sha256:x"}}}`

func TestServersReadsNewTags(t *testing.T) {
	g := ghtest.New(t)
	tagsQuery(g, "pug", fakeTag{"v0.0.68", commitA, "2026-11-24T10:00:00Z"}, fakeTag{"v0.0.72", commitB, "2026-12-01T10:00:00Z"})
	// v0.0.68 is from before protocol.json and captures.
	g.REST("GET", "/repos/pug-sh/pug/contents/protocol.json?ref=v0.0.68", 404, notFound)
	g.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=v0.0.68", 404, notFound)
	v72(g, v72Captures...)
	c := newTestCollector(t, g, nil, imageRoutes(map[string]int{"0.0.68": 200, "0.0.72": 404}))

	got, err := c.servers(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"0.0.68 2026-11-24T10:00:00Z shipped=true protocol=nil tested=nil",
		"0.0.72 2026-12-01T10:00:00Z shipped=false protocol=" + v72Protocol + " tested=[sdk-android/0.4.0 sdk-go/0.1.0 sdk-ios/0.3.0 sdk-react-native/0.2.0]",
	}
	if lines := serverLines(got); !slices.Equal(lines, want) {
		t.Errorf("servers =\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

func TestServersSkipsReactNativeWithoutBothBundles(t *testing.T) {
	g := ghtest.New(t)
	tagsQuery(g, "pug", fakeTag{"v0.0.72", commitB, "2026-12-01T10:00:00Z"})
	v72(g, slices.DeleteFunc(slices.Clone(v72Captures), func(p string) bool { return strings.HasPrefix(p, "sdk-ios/") })...)
	c := newTestCollector(t, g, nil, imageRoutes(map[string]int{"0.0.72": 200}))

	got, err := c.servers(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sdk-android/0.4.0", "sdk-go/0.1.0"}; len(got) != 1 || !slices.Equal(got[0].Tested, want) {
		t.Errorf("servers = %q, want tested %q", serverLines(got), want)
	}
}

func TestServersSkipsReactNativeBundlingAPrerelease(t *testing.T) {
	// A capture that bundles a prerelease never counts, since the data has releases only, but its
	// bundles.json isn't broken: the capture is left out, and the collection doesn't fail, which
	// for a tag, read once, would be on every run.
	g := ghtest.New(t)
	tagsQuery(g, "pug", fakeTag{"v0.0.72", commitB, "2026-12-01T10:00:00Z"})
	v72(g, v72Captures...)
	g.REST("GET", "/repos/pug-sh/pug/git/blobs/"+blobSHA("sdk-react-native/0.2.0/bundles.json"), 200, `{"sdk-android": "0.4.0-rc.1", "sdk-ios": "0.3.0"}`)
	c := newTestCollector(t, g, nil, imageRoutes(map[string]int{"0.0.72": 200}))

	got, err := c.servers(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sdk-android/0.4.0", "sdk-go/0.1.0", "sdk-ios/0.3.0"}; len(got) != 1 || !slices.Equal(got[0].Tested, want) {
		t.Errorf("servers = %q, want tested %q", serverLines(got), want)
	}
}

func TestServersRechecksOnlyUnshipped(t *testing.T) {
	// Only the tags and 0.0.69's image are served: any other read fails the test.
	g := ghtest.New(t)
	tagsQuery(g, "pug", fakeTag{"v0.0.68", commitA, "2026-11-24T10:00:00Z"}, fakeTag{"v0.0.69", commitB, "2026-11-25T10:00:00Z"})
	c := newTestCollector(t, g, nil, imageRoutes(map[string]int{"0.0.69": 200}))
	prev := []Server{
		{Version: "0.0.68", Time: time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC), Shipped: true},
		{Version: "0.0.69", Time: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC), Tested: []string{}},
	}

	got, err := c.servers(context.Background(), prev)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"0.0.68 2026-11-24T10:00:00Z shipped=true protocol=nil tested=nil",
		"0.0.69 2026-11-25T10:00:00Z shipped=true protocol=nil tested=[]",
	}
	if lines := serverLines(got); !slices.Equal(lines, want) {
		t.Errorf("servers =\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

func TestServersFailsOnReadError(t *testing.T) {
	g := ghtest.New(t)
	tagsQuery(g, "pug", fakeTag{"v0.0.72", commitB, "2026-12-01T10:00:00Z"})
	g.REST("GET", "/repos/pug-sh/pug/contents/protocol.json?ref=v0.0.72", 500, `{"message": "Server Error"}`)
	g.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=v0.0.72", 404, notFound)
	c := newTestCollector(t, g, nil, imageRoutes(map[string]int{"0.0.72": 200}))

	if got, err := c.servers(context.Background(), nil); err == nil {
		t.Errorf("servers when protocol.json answers 500 = %q, nil; want an error", serverLines(got))
	}
}

func TestServersRejectsUnreadableProtocol(t *testing.T) {
	for name, protocol := range map[string]string{
		"format 2": `{"format": 2, "packages": {}}`,
		"not JSON": `{"format": 1, "packages": {`,
	} {
		g := ghtest.New(t)
		tagsQuery(g, "pug", fakeTag{"v0.0.72", commitB, "2026-12-01T10:00:00Z"})
		g.REST("GET", "/repos/pug-sh/pug/contents/protocol.json?ref=v0.0.72", 200, fileJSON("protocol.json", protocol))
		g.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=v0.0.72", 404, notFound)
		c := newTestCollector(t, g, nil, imageRoutes(map[string]int{"0.0.72": 200}))

		got, err := c.servers(context.Background(), nil)
		if err == nil || (name == "format 2" && !strings.Contains(err.Error(), "format 2")) {
			t.Errorf("servers with a protocol.json of %s = %q, %v; want an error naming it", name, serverLines(got), err)
		}
	}
}

func TestServersIgnoresOtherTags(t *testing.T) {
	g := ghtest.New(t)
	tagsQuery(g, "pug", fakeTag{"v0.1.0-rc.1", commitA, "2026-11-24T10:00:00Z"}, fakeTag{"latest", commitB, "2026-11-25T10:00:00Z"})
	c := newTestCollector(t, g, nil, nil)

	if got, err := c.servers(context.Background(), nil); err != nil || len(got) != 0 {
		t.Errorf("servers of a prerelease and a moving tag = %q, %v; want none", serverLines(got), err)
	}
}

func TestServersCountsOnlyCaptureDirectories(t *testing.T) {
	g := ghtest.New(t)
	tagsQuery(g, "pug", fakeTag{"v0.0.72", commitB, "2026-12-01T10:00:00Z"})
	v72(g, "README.md", "notes/", "notes/plan.md", "shared/", "shared/0.1.0/", "shared/0.1.0/events.json",
		"sdk-go/", "sdk-go/latest/", "sdk-go/latest/events.json")
	c := newTestCollector(t, g, nil, imageRoutes(map[string]int{"0.0.72": 200}))

	got, err := c.servers(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Tested == nil || len(got[0].Tested) != 0 {
		t.Errorf("servers = %q, want tested [], not nil", serverLines(got))
	}
}

func TestServersRejectsMalformedBundles(t *testing.T) {
	// A bundles.json that names no capture, or something that isn't an SDK repo and its version,
	// is broken: it fails, rather than leave react-native's capture out without a word.
	for name, bundles := range map[string]string{
		"not JSON":       `{"sdk-android": `,
		"null":           `null`,
		"empty":          `{}`,
		"not a repo":     `{"android": "0.4.0", "sdk-ios": "0.3.0"}`,
		"not a version":  `{"sdk-android": "latest", "sdk-ios": "0.3.0"}`,
		"a short one":    `{"sdk-android": "0.4", "sdk-ios": "0.3.0"}`,
		"a broken one":   `{"sdk-android": "0.4.0-", "sdk-ios": "0.3.0"}`,
		"with build tag": `{"sdk-android": "0.4.0+1", "sdk-ios": "0.3.0"}`,
	} {
		g := ghtest.New(t)
		tagsQuery(g, "pug", fakeTag{"v0.0.72", commitB, "2026-12-01T10:00:00Z"})
		v72(g, v72Captures...)
		g.REST("GET", "/repos/pug-sh/pug/git/blobs/"+blobSHA("sdk-react-native/0.2.0/bundles.json"), 200, bundles)
		c := newTestCollector(t, g, nil, imageRoutes(map[string]int{"0.0.72": 200}))

		if got, err := c.servers(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "sdk-react-native/0.2.0/bundles.json") {
			t.Errorf("servers with a bundles.json that's %s = %q, %v; want an error naming it", name, serverLines(got), err)
		}
	}
}

func TestServersFailsOnCaptureReadErrors(t *testing.T) {
	// A read of the captures that fails fails the collection: it mustn't pass for a tag with no
	// captures, which the data would keep, since a tag is read once.
	for name, fail := range map[string]func(g *ghtest.Server){
		"testdata's listing": func(g *ghtest.Server) {
			g.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=v0.0.72", 500, `{"message": "Server Error"}`)
		},
		"the tree": func(g *ghtest.Server) {
			g.REST("GET", "/repos/pug-sh/pug/git/trees/caps?recursive=1", 500, `{"message": "Server Error"}`)
		},
		"a truncated tree": func(g *ghtest.Server) {
			g.REST("GET", "/repos/pug-sh/pug/git/trees/caps?recursive=1", 200,
				strings.Replace(treeJSON(v72Captures...), `"truncated": false`, `"truncated": true`, 1))
		},
		"a bundles.json": func(g *ghtest.Server) {
			g.REST("GET", "/repos/pug-sh/pug/git/blobs/"+blobSHA("sdk-react-native/0.2.0/bundles.json"), 500, `{"message": "Server Error"}`)
		},
	} {
		g := ghtest.New(t)
		tagsQuery(g, "pug", fakeTag{"v0.0.72", commitB, "2026-12-01T10:00:00Z"})
		v72(g, v72Captures...)
		fail(g)
		c := newTestCollector(t, g, nil, imageRoutes(map[string]int{"0.0.72": 200}))

		if got, err := c.servers(context.Background(), nil); err == nil {
			t.Errorf("servers when %s fails = %q, nil; want an error", name, serverLines(got))
		}
	}
}
