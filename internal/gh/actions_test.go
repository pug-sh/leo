package gh_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

func TestCaptureArtifacts(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/sdk-browser/actions/artifacts", 200, `{"total_count": 5, "artifacts": [
	  {"id": 5, "name": "sdk-capture-sdk-browser-0.3.0", "size_in_bytes": 1300, "expired": false, "workflow_run": {"id": 50}},
	  {"id": 4, "name": "sdk-capture-sdk-browser-0.2.0", "size_in_bytes": 1200, "expired": false, "workflow_run": {"id": 40}},
	  {"id": 3, "name": "sdk-check-sdk-browser-40-1", "size_in_bytes": 99, "expired": false, "workflow_run": {"id": 40}},
	  {"id": 2, "name": "sdk-capture-sdk-browser-0.1.9", "size_in_bytes": 1100, "expired": true, "workflow_run": {"id": 20}},
	  {"id": 1, "name": "sdk-capture-sdk-browser-0.1.8", "size_in_bytes": 1000, "expired": false, "workflow_run": {"id": 10}}]}`)
	s.REST("GET", "/repos/pug-sh/sdk-browser/actions/runs/40", 200, `{"id": 40, "event": "push", "head_branch": "v0.2.0",
	  "head_sha": "c40", "repository": {"id": 7}, "head_repository": {"id": 7}}`)
	s.REST("GET", "/repos/pug-sh/sdk-browser/actions/runs/10", 200, `{"id": 10, "event": "pull_request", "head_branch": "patch-1",
	  "head_sha": "c10", "repository": {"id": 7}, "head_repository": {"id": 8}}`)
	// A run that names no repository counts as a fork's, since nothing shows it isn't one.
	s.REST("GET", "/repos/pug-sh/sdk-browser/actions/runs/50", 200, `{"id": 50, "event": "push", "head_branch": "v0.3.0",
	  "head_sha": "c50"}`)
	c, _ := s.Client(true)

	got, err := c.CaptureArtifacts(context.Background(), "sdk-browser")
	if err != nil {
		t.Fatal(err)
	}
	want := []gh.Artifact{
		{ID: 5, Name: "sdk-capture-sdk-browser-0.3.0", Size: 1300, RunID: 50, Event: "push", HeadBranch: "v0.3.0", HeadSHA: "c50", FromFork: true},
		{ID: 4, Name: "sdk-capture-sdk-browser-0.2.0", Size: 1200, RunID: 40, Event: "push", HeadBranch: "v0.2.0", HeadSHA: "c40"},
		{ID: 1, Name: "sdk-capture-sdk-browser-0.1.8", Size: 1000, RunID: 10, Event: "pull_request", HeadBranch: "patch-1", HeadSHA: "c10", FromFork: true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("CaptureArtifacts =\n%+v\nwant\n%+v", got, want)
	}
}

func TestCaptureArtifactsFailsWithoutItsRun(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/sdk-go/actions/artifacts", 200, `{"total_count": 1, "artifacts": [
	  {"id": 4, "name": "sdk-capture-sdk-go-0.0.3", "size_in_bytes": 1200, "expired": false, "workflow_run": {"id": 40}}]}`)
	s.REST("GET", "/repos/pug-sh/sdk-go/actions/runs/40", 502, `{"message": "Server Error"}`)
	c, _ := s.Client(true)
	if got, err := c.CaptureArtifacts(context.Background(), "sdk-go"); err == nil || !strings.Contains(err.Error(), "sdk-go: read run 40") {
		t.Errorf("CaptureArtifacts = %v, %v", got, err)
	}
}

func TestDownloadArtifact(t *testing.T) {
	s := ghtest.New(t)
	s.Redirect("/repos/pug-sh/sdk-browser/actions/artifacts/4/zip", s.URL()+"/blobs/4")
	s.REST("GET", "/blobs/4", 200, "zip bytes")
	s.REST("GET", "/repos/pug-sh/sdk-browser/actions/artifacts/5/zip", 410, `{"message": "Artifact has expired"}`)
	c, _ := s.Client(true)
	ctx := context.Background()

	if got, err := c.DownloadArtifact(ctx, "sdk-browser", 4, 9); err != nil || string(got) != "zip bytes" {
		t.Errorf("DownloadArtifact = %q, %v", got, err)
	}
	if got, err := c.DownloadArtifact(ctx, "sdk-browser", 4, 8); !errors.Is(err, gh.ErrArtifactTooLarge) {
		t.Errorf("DownloadArtifact of a zip over its limit = %q, %v", got, err)
	}
	if got, err := c.DownloadArtifact(ctx, "sdk-browser", 5, 9); err == nil || !strings.Contains(err.Error(), "sdk-browser: download artifact 5") {
		t.Errorf("DownloadArtifact of an expired artifact = %q, %v", got, err)
	}
}

func TestAddLabels(t *testing.T) {
	s := ghtest.New(t)
	s.REST("POST", "/repos/pug-sh/pug/issues/12/labels", 200, `[{"name": "sdk-capture"}]`)
	c, out := s.Client(false)
	if err := c.AddLabels(context.Background(), "pug", 12, "sdk-capture"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "pug#12: add label sdk-capture" {
		t.Errorf("output %q", got)
	}

	c, out = ghtest.New(t).Client(true)
	if err := c.AddLabels(context.Background(), "pug", 0, "sdk-capture", "capture-deferred"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "dry-run: pug: add labels sdk-capture, capture-deferred to the new pull request" {
		t.Errorf("dry-run output %q", got)
	}

	// No labels is nothing to do, and no request.
	c, out = ghtest.New(t).Client(false)
	if err := c.AddLabels(context.Background(), "pug", 12); err != nil || out.Len() > 0 {
		t.Errorf("AddLabels with no labels = %v, output %q", err, out)
	}
}
