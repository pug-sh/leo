package compat

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

// route is one canned answer of the fake registries. check, if set, looks at each request first.
type route struct {
	status int
	header map[string]string
	body   string
	check  func(t *testing.T, r *http.Request)
	// faults come before the answer, one a request: a status, or 0 for a connection that drops.
	faults []int
}

func endpointsAt(base string) Endpoints {
	return Endpoints{NPM: base, RubyGems: base, Pub: base, Maven: base, Crates: base, GHCR: base, BSR: base}
}

// fakeSources serves routes from one server that every endpoint points at. A route's key is the
// method, the escaped path and, after a ?, the unescaped query. Any other request fails the test.
func fakeSources(t *testing.T, routes map[string]route) *sources {
	t.Helper()
	var mu sync.Mutex
	served := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.EscapedPath()
		if r.URL.RawQuery != "" {
			query, _ := url.QueryUnescape(r.URL.RawQuery)
			key += "?" + query
		}
		rt, ok := routes[key]
		if !ok {
			t.Errorf("unexpected request %s", key)
			http.Error(w, "unexpected request", http.StatusTeapot)
			return
		}
		if rt.check != nil {
			rt.check(t, r)
		}
		mu.Lock()
		n := served[key]
		served[key]++
		mu.Unlock()
		if n < len(rt.faults) {
			fault(w, rt.faults[n])
			return
		}
		for k, v := range rt.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(rt.status)
		io.WriteString(w, rt.body)
	}))
	t.Cleanup(srv.Close)
	return quickSources(endpointsAt(srv.URL))
}

// quickSources is newSources retrying as often, without the waits.
func quickSources(ep Endpoints) *sources {
	s := newSources(ep)
	s.waits = make([]time.Duration, len(s.waits))
	return s
}

// fault answers status, or drops the connection for 0.
func fault(w http.ResponseWriter, status int) {
	if status != 0 {
		http.Error(w, "fault", status)
		return
	}
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		panic(err)
	}
	conn.Close()
}

// notFound is GitHub's answer for something that doesn't exist.
const notFound = `{"message": "Not Found"}`

// newTestCollector reads GitHub from g and the registries from routes.
func newTestCollector(t *testing.T, g *ghtest.Server, cfg *config.Config, routes map[string]route) *Collector {
	t.Helper()
	client, _ := g.Client(true)
	return &Collector{gh: client, cfg: cfg, src: fakeSources(t, routes)}
}

// imageRoutes answers ghcr.io's pull token, and a HEAD on each version's manifest with its status.
func imageRoutes(statuses map[string]int) map[string]route {
	routes := map[string]route{"GET /token?scope=repository:pug-sh/pug-server:pull": {status: 200, body: `{"token": "t"}`}}
	for version, status := range statuses {
		routes["HEAD /v2/pug-sh/pug-server/manifests/"+version] = route{status: status}
	}
	return routes
}

// fakeTag is a lightweight tag the fake GitHub lists.
type fakeTag struct{ name, commit, time string }

// tagsQuery has the fake GitHub list repo's tags, on one page.
func tagsQuery(g *ghtest.Server, repo string, tags ...fakeTag) {
	nodes := make([]string, len(tags))
	for i, tag := range tags {
		nodes[i] = fmt.Sprintf(`{"name": %q, "target": {"__typename": "Commit", "oid": %q, "committedDate": %q}}`, tag.name, tag.commit, tag.time)
	}
	g.GraphQL("refs(refPrefix", map[string]string{"name": repo},
		`{"repository": {"refs": {"nodes": [`+strings.Join(nodes, ", ")+`], "pageInfo": {"hasNextPage": false, "endCursor": "end"}}}}`)
}

// fileJSON is the contents API's answer for a file.
func fileJSON(path, content string) string {
	return fmt.Sprintf(`{"type": "file", "path": %q, "sha": "f", "encoding": "base64", "content": %q}`,
		path, base64.StdEncoding.EncodeToString([]byte(content)))
}

// treeJSON is the trees API's answer listing paths, a directory for each path that ends in /.
func treeJSON(paths ...string) string {
	entries := make([]string, len(paths))
	for i, p := range paths {
		if dir, ok := strings.CutSuffix(p, "/"); ok {
			entries[i] = fmt.Sprintf(`{"path": %q, "type": "tree", "sha": "tree-%s"}`, dir, strings.ReplaceAll(dir, "/", "-"))
		} else {
			entries[i] = fmt.Sprintf(`{"path": %q, "type": "blob", "sha": %q}`, p, blobSHA(p))
		}
	}
	return `{"sha": "caps", "truncated": false, "tree": [` + strings.Join(entries, ", ") + `]}`
}

// blobSHA is the sha treeJSON gives the file at path.
func blobSHA(path string) string {
	return "blob-" + strings.ReplaceAll(path, "/", "-")
}
