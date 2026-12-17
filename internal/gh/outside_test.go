package gh_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

func TestOutsideReleases(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/jdecked/twemoji/releases", 200, `[
	  {"tag_name": "v18.0.0-rc.1", "prerelease": true, "html_url": "https://github.com/jdecked/twemoji/releases/tag/v18.0.0-rc.1"},
	  {"tag_name": "v17.1.0", "draft": true, "html_url": "https://github.com/jdecked/twemoji/releases/tag/v17.1.0"},
	  {"tag_name": "v17.0.3", "html_url": "https://github.com/jdecked/twemoji/releases/tag/v17.0.3"},
	  {"tag_name": "v17.0.2", "html_url": "https://github.com/jdecked/twemoji/releases/tag/v17.0.2"}]`)
	c, _ := s.Client(true)
	got, err := c.Outside("jdecked", "twemoji").Releases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []gh.Release{
		{Tag: "v17.0.3", URL: "https://github.com/jdecked/twemoji/releases/tag/v17.0.3"},
		{Tag: "v17.0.2", URL: "https://github.com/jdecked/twemoji/releases/tag/v17.0.2"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Releases = %v, want %v", got, want)
	}
}

// GitHub finds an annotated tag's commit by its whole ref alone, and a lightweight one's by either
// name, so the server answers for the whole ref.
func TestOutsideTagCommit(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/jdecked/twemoji/commits/refs/tags/v17.0.3", 200, "b6b55fef1e8636b540a6d016a4729ca8cdf2e60b")
	c, _ := s.Client(true)
	got, err := c.Outside("jdecked", "twemoji").TagCommit(context.Background(), "v17.0.3")
	if err != nil || got != "b6b55fef1e8636b540a6d016a4729ca8cdf2e60b" {
		t.Errorf("TagCommit = %q, %v", got, err)
	}
}

func TestOutsideDir(t *testing.T) {
	serve := func(svg string) *ghtest.Server {
		s := ghtest.New(t)
		s.REST("GET", "/repos/jdecked/twemoji/git/commits/c1", 200, `{"sha": "c1", "tree": {"sha": "root"}}`)
		s.REST("GET", "/repos/jdecked/twemoji/git/trees/root", 200, `{"tree": [{"path": "assets", "mode": "040000", "type": "tree", "sha": "assets1"}]}`)
		s.REST("GET", "/repos/jdecked/twemoji/git/trees/assets1", 200, `{"tree": [{"path": "svg", "mode": "040000", "type": "tree", "sha": "svg1"}]}`)
		s.REST("GET", "/repos/jdecked/twemoji/git/trees/svg1", 200, svg)
		return s
	}
	ctx := context.Background()

	c, _ := serve(`{"tree": [{"path": "1f600.svg", "mode": "100644", "type": "blob", "sha": "b1"}, {"path": "1f601.svg", "mode": "120000", "type": "blob", "sha": "b2"}]}`).Client(true)
	twemoji := c.Outside("jdecked", "twemoji")
	got, err := twemoji.Dir(ctx, "c1", "assets/svg")
	want := []gh.TreeEntry{{Path: "1f600.svg", Mode: "100644", Type: "blob", SHA: "b1"}, {Path: "1f601.svg", Mode: "120000", Type: "blob", SHA: "b2"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Dir = %v, %v; want %v", got, err, want)
	}
	if _, err := twemoji.Dir(ctx, "c1", "assets/72x72"); err == nil || !strings.Contains(err.Error(), "jdecked/twemoji: no directory assets/72x72 at c1") {
		t.Errorf("Dir of a directory that isn't there = %v", err)
	}

	c, _ = serve(`{"truncated": true, "tree": []}`).Client(true)
	if got, err := c.Outside("jdecked", "twemoji").Dir(ctx, "c1", "assets/svg"); err == nil {
		t.Errorf("Dir of a truncated listing = %v, nil", got)
	}
}

func TestOutsideBlob(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/jdecked/twemoji/git/blobs/b1", 200, "<svg/>")
	c, _ := s.Client(true)
	if got, err := c.Outside("jdecked", "twemoji").Blob(context.Background(), "b1"); err != nil || string(got) != "<svg/>" {
		t.Errorf("Blob = %q, %v", got, err)
	}
}
