package release

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
	"github.com/pug-sh/leo/internal/git/gittest"
)

func TestRemindUnpublished(t *testing.T) {
	const tag, prev = "v0.1.6", "v0.1.5"
	issue := func(state, tag string) string {
		return fmt.Sprintf(`[{"number": 4, "state": %q, "title": %q, "body": %q, "user": {"login": "leo-the-pug[bot]"}}]`,
			state, unpublishedTitle(tag), unpublishedBody("sdk-x", tag, prev))
	}
	opens := []string{`open issue "Publish a GitHub release for v0.1.6" labeled leo, release`}
	tests := []struct {
		name      string
		published bool
		age       time.Duration
		issues    string
		closedBy  string
		want      []string
	}{
		{"opens a reminder", false, 2 * time.Hour, `[]`, "", opens},
		{"waits an hour", false, 30 * time.Minute, `[]`, "", nil},
		{"leaves a published tag alone", true, 2 * time.Hour, `[]`, "", nil},
		{"leaves a current reminder", false, 2 * time.Hour, issue("open", tag), "", nil},
		{"moves a reminder to a newer tag", false, time.Minute, issue("open", prev), "",
			[]string{`sdk-x#4: update to "Publish a GitHub release for v0.1.6"`}},
		{"closes once published", true, 2 * time.Hour, issue("open", tag), "",
			[]string{`sdk-x#4: comment "v0.1.6 has a GitHub release, so I'm closing this."`, "sdk-x#4: close"}},
		{"respects a person's close", false, 2 * time.Hour, issue("closed", tag), "poluruprvn", nil},
		{"reopens for a newer tag", false, 2 * time.Hour, issue("closed", prev), "poluruprvn", opens},
		{"reopens after its own close", false, 2 * time.Hour, issue("closed", tag), gh.BotLogin, opens},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := ghtest.New(t)
			if tt.published {
				s.REST("GET", "/repos/pug-sh/sdk-x/releases/tags/v0.1.6", 200, `{"tag_name": "v0.1.6"}`)
			} else {
				s.REST("GET", "/repos/pug-sh/sdk-x/releases/tags/v0.1.6", 404, `{"message": "Not Found"}`)
			}
			s.REST("GET", "/repos/pug-sh/sdk-x/releases/latest", 200, `{"tag_name": "v0.1.5"}`)
			s.REST("GET", "/repos/pug-sh/sdk-x/issues", 200, tt.issues)
			s.REST("GET", "/repos/pug-sh/sdk-x/issues/4", 200, fmt.Sprintf(`{"number": 4, "state": "closed", "closed_by": {"login": %q}}`, tt.closedBy))
			c, out := s.Client(true)
			r := New(c, &config.Config{}, now)
			if err := r.remindUnpublished(context.Background(), "sdk-x", tag, now.Add(-tt.age)); err != nil {
				t.Fatal(err)
			}
			var got []string
			for line := range strings.SplitSeq(out.String(), "\n") {
				if action, ok := strings.CutPrefix(line, "dry-run: "); ok {
					got = append(got, strings.TrimPrefix(action, "sdk-x: "))
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("actions = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUnpublishedBodyWithoutRelease(t *testing.T) {
	if body := unpublishedBody("sdk-x", "v0.0.1", ""); strings.Contains(body, "compare") {
		t.Errorf("compares with a release that doesn't exist:\n%s", body)
	}
}

func TestTagTime(t *testing.T) {
	f := gittest.Init(t, filepath.Join(t.TempDir(), "x"))
	f.Commit("2026-11-01T00:00:00Z", "Start", "a.go")
	f.Git("2026-11-02T00:00:00Z", "tag", "v0.1.0")
	f.Git("2026-11-03T00:00:00Z", "tag", "-a", "v0.2.0", "-m", "Release")
	for tag, want := range map[string]string{"v0.1.0": "2026-11-01", "v0.2.0": "2026-11-03"} {
		got, err := tagTime(context.Background(), f.Dir, tag)
		if err != nil {
			t.Fatal(err)
		}
		if got.Format(time.DateOnly) != want {
			t.Errorf("%s: %s, want %s", tag, got, want)
		}
	}
}

func TestRemindUnpublishedReadsLatestReminder(t *testing.T) {
	const tag, prev = "v0.1.6", "v0.1.5"
	issue := func(number int, tag string) string {
		return fmt.Sprintf(`{"number": %d, "state": "closed", "title": %q, "body": %q, "user": {"login": "leo-the-pug[bot]"}}`,
			number, unpublishedTitle(tag), unpublishedBody("sdk-x", tag, ""))
	}
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/sdk-x/releases/tags/v0.1.6", 404, `{"message": "Not Found"}`)
	s.REST("GET", "/repos/pug-sh/sdk-x/releases/latest", 404, `{"message": "Not Found"}`)
	s.REST("GET", "/repos/pug-sh/sdk-x/issues?sort=created&direction=desc", 200, "["+issue(4, tag)+","+issue(3, prev)+"]")
	s.REST("GET", "/repos/pug-sh/sdk-x/issues/4", 200, `{"number": 4, "state": "closed", "closed_by": {"login": "poluruprvn"}}`)
	c, out := s.Client(true)
	r := New(c, &config.Config{}, now)
	if err := r.remindUnpublished(context.Background(), "sdk-x", tag, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "dry-run:") {
		t.Errorf("acted after a person closed the latest reminder:\n%s", out)
	}
}

func TestRemindUnpublishedAfterHigherTagIsDeleted(t *testing.T) {
	const tag, deleted = "v0.1.6", "v0.2.0"
	issue := func(number int, state, tag string) string {
		return fmt.Sprintf(`{"number": %d, "state": %q, "title": %q, "body": %q, "user": {"login": "leo-the-pug[bot]"}}`,
			number, state, unpublishedTitle(tag), unpublishedBody("sdk-x", tag, ""))
	}
	tests := []struct {
		name     string
		newer    string
		closedBy string
		want     string
	}{
		{"newer closed, dismissed", "closed", "poluruprvn", ""},
		{"newer open, dismissed", "open", "poluruprvn", "dry-run: sdk-x#5: close"},
		{"newer closed, not dismissed", "closed", gh.BotLogin, `dry-run: sdk-x: open issue "Publish a GitHub release for v0.1.6"`},
		{"newer open, not dismissed", "open", gh.BotLogin, `dry-run: sdk-x#5: update to "Publish a GitHub release for v0.1.6"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := ghtest.New(t)
			s.REST("GET", "/repos/pug-sh/sdk-x/releases/tags/v0.1.6", 404, `{"message": "Not Found"}`)
			s.REST("GET", "/repos/pug-sh/sdk-x/releases/latest", 404, `{"message": "Not Found"}`)
			s.REST("GET", "/repos/pug-sh/sdk-x/issues", 200, "["+issue(5, tt.newer, deleted)+","+issue(4, "closed", tag)+"]")
			s.REST("GET", "/repos/pug-sh/sdk-x/issues/4", 200, fmt.Sprintf(`{"number": 4, "state": "closed", "closed_by": {"login": %q}}`, tt.closedBy))
			c, out := s.Client(true)
			r := New(c, &config.Config{}, now)
			if err := r.remindUnpublished(context.Background(), "sdk-x", tag, now.Add(-2*time.Hour)); err != nil {
				t.Fatal(err)
			}
			if tt.want == "" {
				if strings.Contains(out.String(), "dry-run:") {
					t.Errorf("acted on a dismissed tag:\n%s", out)
				}
			} else if !strings.Contains(out.String(), tt.want) {
				t.Errorf("want %s:\n%s", tt.want, out)
			}
		})
	}
}

func TestRemindUnpublishedAPIError(t *testing.T) {
	for _, status := range []int{403, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			s := ghtest.New(t)
			s.REST("GET", "/repos/pug-sh/sdk-x/releases/tags/v0.1.6", status, `{"message": "No"}`)
			s.REST("GET", "/repos/pug-sh/sdk-x/releases/latest", 200, `{"tag_name": "v0.1.5"}`)
			s.REST("GET", "/repos/pug-sh/sdk-x/issues", 200, `[]`)
			c, out := s.Client(true)
			r := New(c, &config.Config{}, now)
			if err := r.remindUnpublished(context.Background(), "sdk-x", "v0.1.6", now.Add(-2*time.Hour)); err == nil {
				t.Error("no error")
			}
			if strings.Contains(out.String(), "dry-run:") {
				t.Errorf("acted without knowing whether the tag is published:\n%s", out)
			}
		})
	}
}

func TestRunChecksAreIndependent(t *testing.T) {
	const unreleased, unpublished = `open issue "Unreleased changes since v0.1.1"`, `open issue "Publish a GitHub release for v0.2.0"`
	tests := []struct {
		name      string
		branch    string
		tagStatus int
		skip      bool
		wantErr   string
		want      string
		wantNot   string
	}{
		{"unreleased fails", "gone", 404, false, "refs/heads/gone", unpublished, unreleased},
		{"unpublished fails", "main", 500, false, "read the release of v0.2.0", unreleased, unpublished},
		{"unpublished is skipped", "main", 404, true, "", unreleased, unpublished},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			newFixture(t, root, "sdk-x")
			s := ghtest.New(t)
			s.REST("GET", "/orgs/pug-sh/repos", 200, fmt.Sprintf(`[{"name": "sdk-x", "visibility": "public", "default_branch": %q}]`, tt.branch))
			s.REST("GET", "/repos/pug-sh/sdk-x/issues", 200, `[]`)
			s.REST("GET", "/repos/pug-sh/sdk-x/releases/tags/v0.2.0", tt.tagStatus, `{"message": "No"}`)
			s.REST("GET", "/repos/pug-sh/sdk-x/releases/latest", 200, `{"tag_name": "v0.1.1"}`)
			c, out := s.Client(true)
			r := New(c, &config.Config{Repos: map[string]config.Repo{"sdk-x": {SkipUnpublished: tt.skip}}}, now)
			r.cloneURL = func(repo string) string { return filepath.Join(root, repo) }
			err := r.Run(context.Background())
			if tt.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error = %v, want one with %q", err, tt.wantErr)
			}
			if !strings.Contains(out.String(), tt.want) || strings.Contains(out.String(), tt.wantNot) {
				t.Errorf("want %s and not %s:\n%s", tt.want, tt.wantNot, out)
			}
		})
	}
}
