package gh_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

func TestOnBranch(t *testing.T) {
	for _, tt := range []struct {
		status string
		on     bool
	}{
		{"ahead", true},
		{"identical", true},
		{"behind", false},
		{"diverged", false},
	} {
		s := ghtest.New(t)
		s.REST("GET", "/repos/pug-sh/pug/compare/abc...main", 200, fmt.Sprintf(`{"status": %q}`, tt.status))
		c, _ := s.Client(true)
		if on, err := c.OnBranch(context.Background(), "pug", "abc", "main"); err != nil || on != tt.on {
			t.Errorf("OnBranch when main is %s = %v, %v; want %v", tt.status, on, err, tt.on)
		}
	}

	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/pug/compare/abc...main", 404, `{"message": "Not Found"}`)
	c, _ := s.Client(true)
	if on, err := c.OnBranch(context.Background(), "pug", "abc", "main"); err == nil {
		t.Errorf("OnBranch of a commit GitHub doesn't know = %v, nil", on)
	}
}

func TestDirSHA(t *testing.T) {
	readme := `{"type": "file", "name": "README.md", "path": "testdata/README.md", "sha": "f1"}`
	for _, tt := range []struct {
		name    string
		status  int
		body    string
		want    string
		wantErr bool
	}{
		{"listed", 200, `[` + readme + `, {"type": "dir", "name": "sdk-captures", "path": "testdata/sdk-captures", "sha": "abc"}]`, "abc", false},
		{"not listed", 200, `[` + readme + `]`, "", false},
		{"a file of that name", 200, `[{"type": "file", "name": "sdk-captures", "path": "testdata/sdk-captures", "sha": "f2"}]`, "", false},
		{"parent is a file", 200, `{"type": "file", "name": "testdata", "path": "testdata", "sha": "f3", "encoding": "base64", "content": ""}`, "", false},
		{"no parent", 404, `{"message": "Not Found"}`, "", false},
		{"server error", 500, `{"message": "Server Error"}`, "", true},
	} {
		s := ghtest.New(t)
		s.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=v0.0.72", tt.status, tt.body)
		c, _ := s.Client(true)
		got, err := c.DirSHA(context.Background(), "pug", "v0.0.72", "testdata/sdk-captures")
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("%s: DirSHA = %q, %v; want %q, error %v", tt.name, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestTreeListsRecursively(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/pug/git/trees/abc?recursive=1", 200, `{"sha": "abc", "truncated": false, "tree": [
	  {"path": "sdk-go/0.0.3", "mode": "040000", "type": "tree", "sha": "t1"},
	  {"path": "sdk-go/0.0.3/events.json", "mode": "100644", "type": "blob", "sha": "b1", "size": 12}
	]}`)
	c, _ := s.Client(true)
	got, err := c.Tree(context.Background(), "pug", "abc")
	if err != nil {
		t.Fatal(err)
	}
	want := []gh.TreeEntry{
		{Path: "sdk-go/0.0.3", Type: "tree", SHA: "t1"},
		{Path: "sdk-go/0.0.3/events.json", Type: "blob", SHA: "b1"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Tree = %+v, want %+v", got, want)
	}

	s = ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/pug/git/trees/abc?recursive=1", 200, `{"sha": "abc", "truncated": true, "tree": []}`)
	c, _ = s.Client(true)
	if got, err := c.Tree(context.Background(), "pug", "abc"); err == nil {
		t.Errorf("Tree of a truncated listing = %+v, nil", got)
	}
}

func TestCommitTime(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/pug/commits/abc", 200, `{"sha": "abc", "commit": {
	  "author": {"date": "2026-11-25T14:00:00Z"}, "committer": {"date": "2026-11-25T15:00:00Z"}}}`)
	c, _ := s.Client(true)
	got, err := c.CommitTime(context.Background(), "pug", "abc")
	if want := time.Date(2026, 11, 25, 15, 0, 0, 0, time.UTC); err != nil || !got.Equal(want) {
		t.Errorf("CommitTime = %v, %v; want %v", got, err, want)
	}
}
