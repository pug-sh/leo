package compat

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pug-sh/leo/internal/gh/ghtest"
)

const (
	// protoCommit is the Buf commit sdk-browser 0.1.8 pins, pushed from pug's pugCommit.
	protoCommit = "432c927edc274179ad23f1498a6ad20d"
	pugCommit   = "d4c2ea2c8c95c31c9253765889bdf43ef34f9da9"
	getCommits  = "POST /buf.registry.module.v1.CommitService/GetCommits"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// shipped are pug's releases around pugCommit, which was committed on 2026-11-25 at 15:00: 0.0.64
// before it, then 0.0.65 and 0.0.66.
func shipped() []Server {
	return []Server{
		{Version: "0.0.64", Time: at("2026-11-24T10:00:00Z"), Shipped: true, tag: "v0.0.64"},
		{Version: "0.0.65", Time: at("2026-11-25T20:50:00Z"), Shipped: true, tag: "v0.0.65"},
		{Version: "0.0.66", Time: at("2026-11-26T08:40:00Z"), Shipped: true, tag: "v0.0.66"},
	}
}

// bsrRoute answers GetCommits with one commit, counting the calls in calls if it isn't nil.
func bsrRoute(createTime, sourceControlURL string, calls *atomic.Int32) route {
	return route{
		status: 200,
		body:   `{"commits": [{"createTime": "` + createTime + `", "sourceControlUrl": "` + sourceControlURL + `"}]}`,
		check: func(t *testing.T, r *http.Request) {
			if calls != nil {
				calls.Add(1)
			}
		},
	}
}

// pugCommitRoutes has the fake GitHub compare pugCommit with pug's tags: v0.0.64, from before
// it, doesn't contain it, and v0.0.65 answers status.
func pugCommitRoutes(g *ghtest.Server, status string) {
	g.REST("GET", "/repos/pug-sh/pug/compare/"+pugCommit+"...v0.0.64", 200, `{"status": "behind"}`)
	g.REST("GET", "/repos/pug-sh/pug/compare/"+pugCommit+"...v0.0.65", 200, `{"status": "`+status+`"}`)
}

func TestBuiltFromSource(t *testing.T) {
	// v0.0.64 doesn't contain the commit and v0.0.65 does, so 0.0.66 isn't compared: a compare
	// with it would be an unexpected request.
	g := ghtest.New(t)
	pugCommitRoutes(g, "ahead")
	var calls atomic.Int32
	c := newTestCollector(t, g, nil, map[string]route{
		getCommits: bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, &calls),
	})

	want := BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, FirstServer: "0.0.65", How: "source"}
	for range 2 {
		got, err := c.builtFrom(context.Background(), protoCommit, shipped())
		if err != nil || got == nil || *got != want {
			t.Fatalf("builtFrom = %+v, %v; want %+v", got, err, want)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("Buf was asked %d times for one commit, want once", n)
	}
}

func TestBuiltFromAsksEveryShippedServer(t *testing.T) {
	// v0.0.64 is dated before pugCommit, as a lightweight tag on a commit dated before its parent
	// would be, and still contains it: a date can't rule a server out.
	g := ghtest.New(t)
	pugCommitRoutes(g, "ahead")
	g.REST("GET", "/repos/pug-sh/pug/compare/"+pugCommit+"...v0.0.64", 200, `{"status": "ahead"}`)
	c := newTestCollector(t, g, nil, map[string]route{
		getCommits: bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil),
	})

	got, err := c.builtFrom(context.Background(), protoCommit, shipped())
	want := BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, FirstServer: "0.0.64", How: "source"}
	if err != nil || got == nil || *got != want {
		t.Errorf("builtFrom = %+v, %v; want %+v", got, err, want)
	}
}

func TestBuiltFromComparesTheTagPugMade(t *testing.T) {
	// pug tagged 0.0.65 without a v, which releaseVersion takes as well, so the compare names the
	// tag as it is, whether the release is new to the data or in it already.
	for _, prev := range [][]Server{nil, {{Version: "0.0.65", Time: at("2026-11-25T20:50:00Z"), Shipped: true}}} {
		g := ghtest.New(t)
		tagsQuery(g, "pug", fakeTag{"0.0.65", commitA, "2026-11-25T20:50:00Z"})
		g.REST("GET", "/repos/pug-sh/pug/contents/protocol.json?ref=0.0.65", 404, notFound)
		g.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=0.0.65", 404, notFound)
		g.REST("GET", "/repos/pug-sh/pug/compare/"+pugCommit+"...0.0.65", 200, `{"status": "ahead"}`)
		routes := imageRoutes(map[string]int{"0.0.65": 200})
		routes[getCommits] = bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil)
		c := newTestCollector(t, g, nil, routes)

		servers, err := c.servers(context.Background(), prev)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.builtFrom(context.Background(), protoCommit, servers)
		want := BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, FirstServer: "0.0.65", How: "source"}
		if err != nil || got == nil || *got != want {
			t.Errorf("builtFrom from %d known servers = %+v, %v; want %+v", len(prev), got, err, want)
		}
	}
}

func TestBuiltFromTime(t *testing.T) {
	// Buf has no link to pug for the commit, so the first shipped server tagged after it wins.
	g := ghtest.New(t)
	c := newTestCollector(t, g, nil, map[string]route{getCommits: bsrRoute("2026-07-06T06:21:11Z", "", nil)})
	servers := []Server{
		{Version: "0.0.1", Time: at("2026-07-06T06:19:11Z"), Shipped: true},
		{Version: "0.0.2", Time: at("2026-07-06T06:30:00Z"), Shipped: true},
	}

	got, err := c.builtFrom(context.Background(), "739d784162d649a3be748db76d3fafd8", servers)
	want := BuiltFrom{ProtoCommit: "739d784162d649a3be748db76d3fafd8", FirstServer: "0.0.2", How: "time"}
	if err != nil || got == nil || *got != want {
		t.Errorf("builtFrom = %+v, %v; want %+v", got, err, want)
	}
}

func TestBuiltFromWaits(t *testing.T) {
	// v0.0.65 doesn't contain the commit, and 0.0.66, which would, hasn't shipped.
	g := ghtest.New(t)
	pugCommitRoutes(g, "behind")
	c := newTestCollector(t, g, nil, map[string]route{
		getCommits: bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/commit/"+pugCommit, nil),
	})
	servers := shipped()
	servers[2].Shipped = false

	got, err := c.builtFrom(context.Background(), protoCommit, servers)
	want := BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, How: "source"}
	if err != nil || got == nil || *got != want {
		t.Errorf("builtFrom = %+v, %v; want %+v, waiting", got, err, want)
	}
}

func TestBuiltFromRejectsOddSource(t *testing.T) {
	g := ghtest.New(t)
	c := newTestCollector(t, g, nil, map[string]route{
		getCommits: bsrRoute("2026-11-25T15:10:00Z", "https://github.com/pug-sh/pug/tree/main", nil),
	})
	if got, err := c.builtFrom(context.Background(), protoCommit, shipped()); err == nil {
		t.Errorf("builtFrom of a source link that names no commit = %+v, nil; want an error", got)
	}
}
