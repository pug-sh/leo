package compat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// publishedLines renders versions one per line with their times in UTC, so a list compares at once.
func publishedLines(ps []Published) []string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.Version + " " + p.Time.UTC().Format(time.RFC3339)
	}
	return lines
}

func TestPublishedNPM(t *testing.T) {
	s := fakeSources(t, map[string]route{
		"GET /@pug-sh%2Fbrowser": {status: 200, body: `{"name": "@pug-sh/browser",
		  "versions": {"0.0.0-stage": {"version": "0.0.0-stage"}, "0.1.0": {"version": "0.1.0"}},
		  "time": {"created": "2026-08-01T09:00:00.000Z", "modified": "2026-08-09T09:00:00.000Z",
		    "0.0.0-stage": "2026-08-01T09:00:00.000Z", "0.1.0": "2026-08-08T10:00:00.000Z"}}`},
	})
	got, err := s.published(context.Background(), "npm:@pug-sh/browser", nil)
	want := []string{"0.1.0 2026-08-08T10:00:00Z"}
	if err != nil || !slices.Equal(publishedLines(got), want) {
		t.Errorf("published(npm) = %q, %v; want %q", publishedLines(got), err, want)
	}
}

func TestPublishedRubyGems(t *testing.T) {
	s := fakeSources(t, map[string]route{
		"GET /api/v1/versions/pug-sh.json": {status: 200, body: `[
		  {"number": "0.2.0", "created_at": "2026-11-20T10:00:00.000Z", "prerelease": false},
		  {"number": "0.3.0.pre", "prerelease": true}]`},
	})
	got, err := s.published(context.Background(), "gem:pug-sh", nil)
	want := []string{"0.2.0 2026-11-20T10:00:00Z"}
	if err != nil || !slices.Equal(publishedLines(got), want) {
		t.Errorf("published(gem) = %q, %v; want %q", publishedLines(got), err, want)
	}
}

func TestPublishedPub(t *testing.T) {
	s := fakeSources(t, map[string]route{
		"GET /api/packages/pug_flutter": {status: 200, body: `{"name": "pug_flutter", "versions": [
		  {"version": "0.0.1", "published": "2026-09-01T10:00:00.000Z"},
		  {"version": "0.1.0-dev.1", "published": "2026-09-02T10:00:00.000Z"}]}`},
	})
	got, err := s.published(context.Background(), "pub:pug_flutter", nil)
	want := []string{"0.0.1 2026-09-01T10:00:00Z"}
	if err != nil || !slices.Equal(publishedLines(got), want) {
		t.Errorf("published(pub) = %q, %v; want %q", publishedLines(got), err, want)
	}
}

func TestPublishedCrates(t *testing.T) {
	ua := func(t *testing.T, r *http.Request) {
		if !strings.HasPrefix(r.UserAgent(), "leo ") {
			t.Errorf("User-Agent = %q, want leo's", r.UserAgent())
		}
	}
	s := fakeSources(t, map[string]route{
		"GET /api/v1/crates/pug-sdk/versions?per_page=100": {status: 200, check: ua, body: `{"versions": [
		  {"num": "0.2.0", "created_at": "2026-09-03T10:00:00Z", "yanked": false},
		  {"num": "0.1.1", "created_at": "2026-09-02T10:00:00Z", "yanked": true}],
		  "meta": {"next_page": "?per_page=100&seek=abc"}}`},
		"GET /api/v1/crates/pug-sdk/versions?per_page=100&seek=abc": {status: 200, check: ua, body: `{"versions": [
		  {"num": "0.1.0", "created_at": "2026-09-01T10:00:00Z", "yanked": false},
		  {"num": "0.1.0-rc.1", "created_at": "2026-08-31T10:00:00Z", "yanked": false}],
		  "meta": {"next_page": null}}`},
	})
	got, err := s.published(context.Background(), "crates:pug-sdk", nil)
	want := []string{"0.1.0 2026-09-01T10:00:00Z", "0.2.0 2026-09-03T10:00:00Z"}
	if err != nil || !slices.Equal(publishedLines(got), want) {
		t.Errorf("published(crates) = %q, %v; want %q", publishedLines(got), err, want)
	}
}

func TestPublishedCratesUnpublished(t *testing.T) {
	s := fakeSources(t, map[string]route{
		"GET /api/v1/crates/pug-sdk/versions?per_page=100": {status: 404, body: `{"errors":[{"detail":"crate does not exist"}]}`},
	})
	got, err := s.published(context.Background(), "crates:pug-sdk", nil)
	if err != nil || len(got) != 0 {
		t.Errorf("published(crates) = %q, %v; want none", publishedLines(got), err)
	}
}

func TestPublishedMaven(t *testing.T) {
	// 0.2.0 is tagged, so its time comes from the tag: only 0.3.0's pom is asked for one, and a
	// HEAD on 0.2.0's would be an unexpected request.
	s := fakeSources(t, map[string]route{
		"GET /sh/pug/android/maven-metadata.xml": {status: 200, body: `<?xml version="1.0" encoding="UTF-8"?>
<metadata><groupId>sh.pug</groupId><artifactId>android</artifactId><versioning>
<latest>0.3.0</latest><release>0.3.0</release>
<versions><version>0.2.0</version><version>0.3.0</version></versions>
<lastUpdated>20261125100000</lastUpdated></versioning></metadata>`},
		"HEAD /sh/pug/android/0.3.0/android-0.3.0.pom": {status: 200, header: map[string]string{"Last-Modified": "Wed, 25 Nov 2026 10:00:00 GMT"}},
	})
	got, err := s.published(context.Background(), "maven:sh.pug:android", map[string]bool{"0.2.0": true})
	want := []string{"0.2.0 0001-01-01T00:00:00Z", "0.3.0 2026-11-25T10:00:00Z"}
	if err != nil || !slices.Equal(publishedLines(got), want) {
		t.Errorf("published(maven) = %q, %v; want %q", publishedLines(got), err, want)
	}
}

func TestPublishedFailsOnServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	s := quickSources(endpointsAt(srv.URL))
	for _, registry := range []string{"npm:@pug-sh/browser", "gem:pug-sh", "pub:pug_flutter", "maven:sh.pug:android"} {
		if got, err := s.published(context.Background(), registry, nil); err == nil {
			t.Errorf("published(%s) when the registry answers 500 = %q, nil; want an error", registry, publishedLines(got))
		}
	}

	// Maven lists the version, then fails to say when it was published.
	s = fakeSources(t, map[string]route{
		"GET /sh/pug/android/maven-metadata.xml": {status: 200, body: `<metadata><versioning><versions>
<version>0.3.0</version></versions></versioning></metadata>`},
		"HEAD /sh/pug/android/0.3.0/android-0.3.0.pom": {status: 500},
	})
	if got, err := s.published(context.Background(), "maven:sh.pug:android", nil); err == nil {
		t.Errorf("published(maven) when the pom answers 500 = %q, nil; want an error", publishedLines(got))
	}
}

func TestPublishedIsEmptyBeforeTheFirstPublish(t *testing.T) {
	// Each registry answers 404 for a package it doesn't have yet, which only means that nothing is
	// published: an SDK whose first release isn't out mustn't fail the whole collection.
	s := fakeSources(t, map[string]route{
		"GET /@pug-sh%2Fbrowser":                 {status: 404, body: `{"error": "Not found"}`},
		"GET /api/v1/versions/pug-sh.json":       {status: 404, body: "This rubygem could not be found."},
		"GET /api/packages/pug_flutter":          {status: 404, body: `{"error": {"code": "NotFound"}}`},
		"GET /sh/pug/android/maven-metadata.xml": {status: 404},
	})
	for _, registry := range []string{"npm:@pug-sh/browser", "gem:pug-sh", "pub:pug_flutter", "maven:sh.pug:android"} {
		if got, err := s.published(context.Background(), registry, nil); err != nil || len(got) != 0 {
			t.Errorf("published(%s) of a package not published yet = %q, %v; want none, nil", registry, publishedLines(got), err)
		}
	}

	// A version that Maven lists has a pom: only the listing's 404 means none.
	s = fakeSources(t, map[string]route{
		"GET /sh/pug/android/maven-metadata.xml": {status: 200, body: `<metadata><versioning><versions>
<version>0.3.0</version></versions></versioning></metadata>`},
		"HEAD /sh/pug/android/0.3.0/android-0.3.0.pom": {status: 404},
	})
	if got, err := s.published(context.Background(), "maven:sh.pug:android", nil); err == nil {
		t.Errorf("published(maven) when a listed version's pom answers 404 = %q, nil; want an error", publishedLines(got))
	}
}

func TestPublishedNeedsEachTime(t *testing.T) {
	// A version listed without its publish time, null or left out, would go in the data at year 1:
	// the answer is broken, so it fails.
	for registry, rt := range map[string]struct{ key, body string }{
		"npm:@pug-sh/browser": {"GET /@pug-sh%2Fbrowser", `{"versions": {"0.1.0": {}}, "time": {"0.1.0": null}}`},
		"gem:pug-sh":          {"GET /api/v1/versions/pug-sh.json", `[{"number": "0.2.0", "prerelease": false}]`},
		"pub:pug_flutter":     {"GET /api/packages/pug_flutter", `{"versions": [{"version": "0.0.1", "published": null}]}`},
	} {
		s := fakeSources(t, map[string]route{rt.key: {status: 200, body: rt.body}})
		if got, err := s.published(context.Background(), registry, nil); err == nil {
			t.Errorf("published(%s) of a version without its time = %q, nil; want an error", registry, publishedLines(got))
		}
	}
}

func TestPublishedRejectsUnknownKind(t *testing.T) {
	s := fakeSources(t, nil)
	for _, registry := range []string{"cargo:pug", "tags"} {
		kind, _, _ := strings.Cut(registry, ":")
		if _, err := s.published(context.Background(), registry, nil); err == nil || !strings.Contains(err.Error(), kind) {
			t.Errorf("published(%s) = %v, want an error naming %s", registry, err, kind)
		}
	}
}

func checkManifestRequest(t *testing.T, r *http.Request) {
	if got := r.Header.Get("Authorization"); got != "Bearer t" {
		t.Errorf("manifest request Authorization = %q, want Bearer t", got)
	}
	accept := strings.Join(r.Header.Values("Accept"), ", ")
	for _, media := range []string{"application/vnd.oci.image.index.v1+json", "application/vnd.docker.distribution.manifest.list.v2+json"} {
		if !strings.Contains(accept, media) {
			t.Errorf("manifest request Accept = %q, want it to include %s", accept, media)
		}
	}
}

func TestImageExists(t *testing.T) {
	s := fakeSources(t, map[string]route{
		"GET /token?scope=repository:pug-sh/pug-server:pull": {status: 200, body: `{"token": "t"}`},
		"HEAD /v2/pug-sh/pug-server/manifests/0.0.69":        {status: 200, check: checkManifestRequest},
		"HEAD /v2/pug-sh/pug-server/manifests/0.0.70":        {status: 404, check: checkManifestRequest},
	})
	for _, tt := range []struct {
		version string
		want    bool
	}{
		{"0.0.69", true},
		{"0.0.70", false},
	} {
		if got, err := s.imageExists(context.Background(), tt.version); err != nil || got != tt.want {
			t.Errorf("imageExists(%s) = %v, %v; want %v", tt.version, got, err, tt.want)
		}
	}
}

func TestImageExistsFailsOnServerError(t *testing.T) {
	for name, routes := range map[string]map[string]route{
		"the token": {
			"GET /token?scope=repository:pug-sh/pug-server:pull": {status: 500},
		},
		"the manifest": {
			"GET /token?scope=repository:pug-sh/pug-server:pull": {status: 200, body: `{"token": "t"}`},
			"HEAD /v2/pug-sh/pug-server/manifests/0.0.69":        {status: 500},
		},
	} {
		s := fakeSources(t, routes)
		if got, err := s.imageExists(context.Background(), "0.0.69"); err == nil {
			t.Errorf("imageExists when %s answers 500 = %v, nil; want an error", name, got)
		}
	}
}

func TestBSRCommit(t *testing.T) {
	const (
		id  = "c78730668928485697067836bcbc4a1b"
		src = "https://github.com/pug-sh/pug/commit/bfd3eb1d3dad495cf47fdbd86d89efd5e1deaaf9"
		rpc = "POST /buf.registry.module.v1.CommitService/GetCommits"
	)
	check := func(t *testing.T, r *http.Request) {
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("GetCommits Content-Type = %q, want application/json", got)
		}
		if got := r.Header.Get("Connect-Protocol-Version"); got != "1" {
			t.Errorf("GetCommits Connect-Protocol-Version = %q, want 1", got)
		}
		body, _ := io.ReadAll(r.Body)
		if want := `{"resourceRefs":[{"id":"` + id + `"}]}`; string(body) != want {
			t.Errorf("GetCommits body = %s, want %s", body, want)
		}
	}
	s := fakeSources(t, map[string]route{
		rpc: {status: 200, check: check, body: `{"commits": [{"id": "` + id + `",
		  "createTime": "2026-11-16T22:25:16.194077Z", "sourceControlUrl": "` + src + `"}]}`},
	})
	got, err := s.bsrCommit(context.Background(), id)
	want := bsrCommit{CreateTime: time.Date(2026, 11, 16, 22, 25, 16, 194077000, time.UTC), SourceControlURL: src}
	if err != nil || !got.CreateTime.Equal(want.CreateTime) || got.SourceControlURL != want.SourceControlURL {
		t.Errorf("bsrCommit = %+v, %v; want %+v", got, err, want)
	}

	s = fakeSources(t, map[string]route{
		rpc: {status: 404, body: `{"code": "not_found", "message": "commit not found"}`},
	})
	if got, err := s.bsrCommit(context.Background(), id); err == nil {
		t.Errorf("bsrCommit of a commit Buf doesn't know = %+v, nil; want an error", got)
	}

	// Without its time, a commit pushed without a source would be placed before every server.
	s = fakeSources(t, map[string]route{
		rpc: {status: 200, body: `{"commits": [{"id": "` + id + `", "sourceControlUrl": ""}]}`},
	})
	if got, err := s.bsrCommit(context.Background(), id); err == nil {
		t.Errorf("bsrCommit of a commit without its createTime = %+v, nil; want an error", got)
	}
}

func TestRequestsRetryFaultsThatPass(t *testing.T) {
	// Two faults that may pass meet each request before its answer, and it's sent again each
	// time: a GET, the HEAD on a manifest, and Buf's POST, with its body every time.
	const id = "c78730668928485697067836bcbc4a1b"
	checkBody := func(t *testing.T, r *http.Request) {
		if body, _ := io.ReadAll(r.Body); string(body) != `{"resourceRefs":[{"id":"`+id+`"}]}` {
			t.Errorf("GetCommits body = %q", body)
		}
	}
	s := fakeSources(t, map[string]route{
		"GET /@pug-sh%2Fbrowser":                             {faults: []int{502, 429}, status: 200, body: `{"versions": {"0.1.0": {}}, "time": {"0.1.0": "2026-08-08T10:00:00.000Z"}}`},
		"GET /token?scope=repository:pug-sh/pug-server:pull": {faults: []int{0, 503}, status: 200, body: `{"token": "t"}`},
		"HEAD /v2/pug-sh/pug-server/manifests/0.0.69":        {faults: []int{500, 0}, status: 200},
		"POST /buf.registry.module.v1.CommitService/GetCommits": {faults: []int{504, 0}, status: 200, check: checkBody,
			body: `{"commits": [{"createTime": "2026-11-16T22:25:16Z", "sourceControlUrl": ""}]}`},
	})
	// A connection of its own for each request: when a reused one drops, the transport sends a
	// GET or a HEAD again itself, and do wouldn't be what retried it.
	s.http.Transport = &http.Transport{DisableKeepAlives: true}
	ctx := context.Background()
	if got, err := s.published(ctx, "npm:@pug-sh/browser", nil); err != nil || len(got) != 1 {
		t.Errorf("published(npm) = %q, %v; want 0.1.0", publishedLines(got), err)
	}
	if got, err := s.imageExists(ctx, "0.0.69"); err != nil || !got {
		t.Errorf("imageExists(0.0.69) = %v, %v; want true", got, err)
	}
	if got, err := s.bsrCommit(ctx, id); err != nil || got.CreateTime.IsZero() {
		t.Errorf("bsrCommit = %+v, %v; want its commit", got, err)
	}
}

func TestRequestsFailOnFaultsThatStay(t *testing.T) {
	// Three tries, and a fault that can't pass, such as a 403, isn't tried again.
	for name, faults := range map[string][]int{"three 502s": {502, 502, 502}, "a 403": {403}} {
		s := fakeSources(t, map[string]route{
			"GET /@pug-sh%2Fbrowser": {faults: faults, status: 200, body: `{"versions": {"0.1.0": {}}, "time": {"0.1.0": "2026-08-08T10:00:00.000Z"}}`},
		})
		want := fmt.Sprint(faults[len(faults)-1])
		if got, err := s.published(context.Background(), "npm:@pug-sh/browser", nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("published(npm) after %s = %q, %v; want an error naming %s", name, publishedLines(got), err, want)
		}
	}
}

func TestRequestsStopRetryingWhenTheContextEnds(t *testing.T) {
	// The wait before a retry ends with the context: a run that's stopped doesn't wait it out. The
	// context ends once the 502 is answered, while the request waits to be sent again.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := fakeSources(t, map[string]route{
		"GET /@pug-sh%2Fbrowser": {faults: []int{502}, status: 200, check: func(*testing.T, *http.Request) { time.AfterFunc(50*time.Millisecond, cancel) }},
	})
	s.waits = []time.Duration{time.Hour}
	done := make(chan error, 1)
	go func() {
		_, err := s.published(ctx, "npm:@pug-sh/browser", nil)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("published once the context ended = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("published waited out its retry after the context ended")
	}
}
