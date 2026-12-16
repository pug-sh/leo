package release

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/git"
)

// publishWait leaves time to write the notes, or for a release workflow to publish the release.
const publishWait = time.Hour

// remindUnpublished opens, updates or closes the repo's reminder that tag, its highest release
// tag, has no GitHub release. Lower tags don't count, since one release's notes can cover several.
func (r *Releaser) remindUnpublished(ctx context.Context, repo, tag string, tagged time.Time) error {
	published, err := r.c.Published(ctx, repo, tag)
	if err != nil {
		return err
	}
	issues, err := r.c.LeoIssues(ctx, repo, gh.MarkerUnpublished)
	if err != nil {
		return err
	}
	var open *gh.Issue
	for i := range issues {
		if issues[i].Open {
			open = &issues[i]
			break
		}
	}
	if published {
		if open == nil {
			return nil
		}
		return r.c.CloseIssue(ctx, repo, open.Number, fmt.Sprintf("%s has a GitHub release, so I'm closing this.", tag))
	}

	r.c.Logf("%s: %s has no GitHub release", repo, tag)
	if open == nil {
		if r.now.Sub(tagged) < publishWait {
			return nil
		}
		if len(issues) > 0 {
			last := issues[0]
			// Someone closed Leo's reminder for this tag: only a higher tag brings it back.
			if args, _ := gh.ParseMarker(last.Body, gh.MarkerUnpublished); len(args) == 1 && args[0] == tag {
				byPerson, err := r.c.ClosedByPerson(ctx, repo, last.Number)
				if err != nil {
					return err
				}
				if byPerson {
					return nil
				}
			}
		}
	}
	prev, _, err := r.c.LatestRelease(ctx, repo)
	if err != nil {
		return err
	}
	title, body := unpublishedTitle(tag), unpublishedBody(repo, tag, prev.Tag)
	if open == nil {
		_, err = r.c.CreateIssue(ctx, repo, title, body)
		return err
	}
	if open.Title == title && open.Body == body {
		return nil
	}
	return r.c.EditIssue(ctx, repo, open.Number, title, body)
}

func unpublishedTitle(tag string) string {
	return "Publish a GitHub release for " + tag
}

func unpublishedBody(repo, tag, prev string) string {
	repoURL := "https://github.com/" + gh.Org + "/" + repo
	var b strings.Builder
	fmt.Fprintf(&b, "[%s](%s/tree/%s) is tagged, but it has no GitHub release.\n\n", tag, repoURL, tag)
	fmt.Fprintf(&b, "[Write its release notes](%s/releases/new?tag=%s) in plain words, for the people who use it.", repoURL, url.QueryEscape(tag))
	if prev != "" {
		fmt.Fprintf(&b, " The last release was [%s](%s/releases/tag/%s), so cover [everything since](%s/compare/%s...%s).",
			prev, repoURL, prev, repoURL, prev, tag)
	}
	b.WriteString("\n\nI'll close this once the release is published.\n\n")
	b.WriteString(gh.Marker(gh.MarkerUnpublished, tag))
	return b.String()
}

// tagTime is when an annotated tag was made, or the commit's date for a lightweight one.
func tagTime(ctx context.Context, dir, tag string) (time.Time, error) {
	out, err := git.Run(ctx, dir, "for-each-ref", "--format=%(creatordate:unix)", "refs/tags/"+tag)
	if err != nil {
		return time.Time{}, err
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("time of %s: %w", tag, err)
	}
	return time.Unix(sec, 0).UTC(), nil
}
