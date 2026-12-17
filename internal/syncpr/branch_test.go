package syncpr

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

var branch = Branch{Repo: "sdk-a", Name: "leo/sync", Base: "main"}

func TestShown(t *testing.T) {
	closed := func(head, mergedAt string) string {
		return fmt.Sprintf(`[{"number": 4, "head": {"sha": %q}, "merged_at": %s}]`, head, mergedAt)
	}
	for _, tt := range []struct {
		name   string
		closed string
		shown  bool
	}{
		{"no pull request yet", `[]`, false},
		{"closed at the tip", closed("tip", "null"), true},
		{"closed before the branch moved", closed("old", "null"), false},
		{"merged at the tip", closed("tip", `"2026-11-29T00:00:00Z"`), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := ghtest.New(t)
			s.REST("GET", "/repos/pug-sh/sdk-a/pulls?state=closed", 200, tt.closed)
			c, out := s.Client(true)
			if shown, err := branch.Shown(context.Background(), c, nil, "tip"); err != nil || shown != tt.shown {
				t.Errorf("Shown = %v, %v; want %v\n%s", shown, err, tt.shown, out)
			}
		})
	}

	c, _ := ghtest.New(t).Client(true)
	if shown, err := branch.Shown(context.Background(), c, &gh.PR{Number: 5}, "tip"); err != nil || !shown {
		t.Errorf("Shown with an open pull request = %v, %v", shown, err)
	}
}

func TestLeaveAloneWithoutAPullRequest(t *testing.T) {
	c, out := ghtest.New(t).Client(true)
	err := branch.LeaveAlone(context.Background(), c, nil, gh.MarkerProtosLocked, "key", "Left alone.")
	if err == nil || !strings.Contains(err.Error(), "leo/sync has commits from someone else and no open pull request: delete the branch to resume syncing") {
		t.Errorf("LeaveAlone = %v", err)
	}
	if out.Len() > 0 {
		t.Errorf("wrote:\n%s", out)
	}
}

func TestSettle(t *testing.T) {
	leo := &gh.PR{Number: 7, Author: gh.BotLogin}
	for _, tt := range []struct {
		name    string
		pr      *gh.PR
		commits string
		want    string
	}{
		{"Leo's branch", leo, `[{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]`,
			"dry-run: sdk-a#7: comment \"Done.\"\ndry-run: sdk-a#7: close\ndry-run: sdk-a: delete branch leo/sync"},
		{"someone else's commits", leo, `[{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}, {"sha": "c2", "author": {"login": "someone"}}]`,
			"sdk-a: #7 has commits from someone else, so I've left it open"},
		{"someone else's pull request", &gh.PR{Number: 7, Author: "someone"}, "",
			"sdk-a: someone else opened #7, so I've left it open"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := ghtest.New(t)
			if tt.commits != "" {
				s.REST("GET", "/repos/pug-sh/sdk-a/compare/main...leo/sync", 200, `{"commits": `+tt.commits+`}`)
			}
			c, out := s.Client(true)
			if err := branch.Settle(context.Background(), c, tt.pr, "Done."); err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(out.String()); got != tt.want {
				t.Errorf("output:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

func TestPublishKeepsSomeoneElsesPullRequest(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/sdk-a/compare/base...main", 200, `{"status": "ahead"}`)
	s.REST("GET", "/repos/pug-sh/sdk-a/git/ref/heads/leo/sync", 200, `{"object": {"sha": "tip"}}`)
	s.REST("GET", "/repos/pug-sh/sdk-a/git/commits/base", 200, `{"sha": "base", "tree": {"sha": "basetree"}}`)
	c, out := s.Client(true)
	u := Update{
		Parent: "base", Changes: []gh.Change{{Path: "a.txt", Mode: "100644", Content: []byte("a\n")}},
		Message: "Sync", Title: "Sync", Body: "Synced.", Tip: "tip",
		PR: &gh.PR{Number: 7, Author: "someone", Title: "My sync", Body: "Mine."},
	}
	if err := branch.Publish(context.Background(), c, u); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "dry-run: sdk-a: force leo/sync to the new commit") {
		t.Errorf("didn't move the branch:\n%s", out)
	}
	if strings.Contains(out.String(), "sdk-a#7: update") {
		t.Errorf("edited someone else's pull request:\n%s", out)
	}
}

// Replacing a branch past workflow changes deletes it, which would close someone else's pull
// request, so the server has no answer for the delete.
func TestPublishWontReplaceSomeoneElsesPullRequest(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/sdk-a/compare/base...main", 200, `{"status": "ahead"}`)
	s.REST("GET", "/repos/pug-sh/sdk-a/git/ref/heads/leo/sync", 200, `{"object": {"sha": "tip"}}`)
	s.REST("GET", "/repos/pug-sh/sdk-a/git/commits/base", 200, `{"sha": "base", "tree": {"sha": "basetree"}}`)
	s.REST("POST", "/repos/pug-sh/sdk-a/git/trees", 201, `{"sha": "newtree"}`)
	s.REST("POST", "/repos/pug-sh/sdk-a/git/commits", 201, `{"sha": "0123456789abcdef"}`)
	s.REST("PATCH", "/repos/pug-sh/sdk-a/git/refs/heads/leo/sync", 422,
		"{\"message\": \"refusing to allow a GitHub App to create or update workflow `.github/workflows/ci.yml` without `workflows` permission\"}")
	c, out := s.Client(false)
	u := Update{
		Parent: "base", Changes: []gh.Change{{Path: "a.txt", Mode: "100644", Content: []byte("a\n")}},
		Message: "Sync", Title: "Sync", Body: "Synced.", Tip: "tip",
		PR: &gh.PR{Number: 8, Author: "someone"},
	}
	err := branch.Publish(context.Background(), c, u)
	if err == nil || !strings.Contains(err.Error(), "replacing the branch would close #8, which someone else opened: close it to resume syncing") {
		t.Errorf("Publish = %v\n%s", err, out)
	}
}

// Someone can push to the branch, or delete it, after the sync checked whose commits it has.
func TestPublishLeavesABranchThatChanged(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		ref    string
	}{
		{"moved", 200, `{"object": {"sha": "0123456789abcdef"}}`},
		{"deleted", 404, `{"message": "Not Found"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := ghtest.New(t)
			s.REST("GET", "/repos/pug-sh/sdk-a/compare/base...main", 200, `{"status": "identical"}`)
			s.REST("GET", "/repos/pug-sh/sdk-a/git/commits/base", 200, `{"sha": "base", "tree": {"sha": "basetree"}}`)
			s.REST("GET", "/repos/pug-sh/sdk-a/git/ref/heads/leo/sync", tt.status, tt.ref)
			c, out := s.Client(true)
			u := Update{
				Parent: "base", Changes: []gh.Change{{Path: "a.txt", Mode: "100644", Content: []byte("a\n")}},
				Message: "Sync", Title: "Sync", Body: "Synced.", Tip: "tip", PR: &gh.PR{Number: 7, Author: gh.BotLogin},
			}
			if err := branch.Publish(context.Background(), c, u); err == nil || !strings.Contains(err.Error(), "sdk-a: leo/sync changed while I worked, so I've left it alone") {
				t.Errorf("Publish = %v", err)
			}
			if strings.Contains(out.String(), "force") || strings.Contains(out.String(), "update to") {
				t.Errorf("changed the branch or its pull request:\n%s", out)
			}
		})
	}
}

func TestPublishReportsAFailedForce(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/sdk-a/compare/base...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/sdk-a/git/commits/base", 200, `{"sha": "base", "tree": {"sha": "basetree"}}`)
	s.REST("GET", "/repos/pug-sh/sdk-a/git/ref/heads/leo/sync", 200, `{"object": {"sha": "tip"}}`)
	s.REST("POST", "/repos/pug-sh/sdk-a/git/trees", 201, `{"sha": "newtree"}`)
	s.REST("POST", "/repos/pug-sh/sdk-a/git/commits", 201, `{"sha": "0123456789abcdef"}`)
	s.REST("PATCH", "/repos/pug-sh/sdk-a/git/refs/heads/leo/sync", 500, `{"message": "Server Error"}`)
	c, _ := s.Client(false)
	u := Update{
		Parent: "base", Changes: []gh.Change{{Path: "a.txt", Mode: "100644", Content: []byte("a\n")}},
		Message: "Sync", Title: "Sync", Body: "Synced.", Tip: "tip", PR: &gh.PR{Number: 7, Author: gh.BotLogin, Title: "Sync", Body: "Synced."},
	}
	if err := branch.Publish(context.Background(), c, u); err == nil || !strings.Contains(err.Error(), "sdk-a: force leo/sync") {
		t.Errorf("Publish = %v", err)
	}
}

// A tree that fails its check stays uncommitted: the server has no answer for a commit.
func TestPublishChecksTheTreeBeforeCommitting(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/sdk-a/compare/base...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/sdk-a/git/commits/base", 200, `{"sha": "base", "tree": {"sha": "basetree"}}`)
	s.REST("POST", "/repos/pug-sh/sdk-a/git/trees", 201, `{"sha": "newtree"}`)
	var checked []string
	u := Update{
		Parent: "base", Changes: []gh.Change{{Path: "a.txt", Mode: "100644", Content: []byte("a\n")}},
		Message: "Sync", Title: "Sync", Body: "Synced.",
		Check: func(_ context.Context, tree string) error {
			checked = append(checked, tree)
			return errors.New("not what I wrote")
		},
	}
	c, _ := s.Client(false)
	if err := branch.Publish(context.Background(), c, u); err == nil || !strings.Contains(err.Error(), "not what I wrote") {
		t.Errorf("Publish = %v", err)
	}
	if !slices.Equal(checked, []string{"newtree"}) {
		t.Errorf("checked %q, want the new tree once", checked)
	}

	// A dry run makes no tree to check.
	checked = nil
	c, out := s.Client(true)
	if err := branch.Publish(context.Background(), c, u); err != nil {
		t.Errorf("Publish in a dry run = %v\n%s", err, out)
	}
	if len(checked) > 0 {
		t.Errorf("a dry run checked %q", checked)
	}
}
