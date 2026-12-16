package gh

import (
	"context"
	"fmt"
	"slices"
	"sort"

	"github.com/google/go-github/v93/github"
)

type Repo struct {
	Name          string
	DefaultBranch string
	Topics        []string
}

func (r Repo) HasTopic(topic string) bool {
	return slices.Contains(r.Topics, topic)
}

// Repos lists the repos in scope: public, not archived and not forks.
func (c *Client) Repos(ctx context.Context) ([]Repo, error) {
	opts := &github.RepositoryListByOrgOptions{Type: "public", PerPage: 100}
	var repos []Repo
	for {
		page, resp, err := c.rest.Repositories.ListByOrg(ctx, Org, opts)
		if err != nil {
			return nil, err
		}
		for _, r := range page {
			if r.GetArchived() || r.GetFork() || r.GetPrivate() || r.GetVisibility() != "public" {
				continue
			}
			repos = append(repos, Repo{Name: r.GetName(), DefaultBranch: r.GetDefaultBranch(), Topics: r.Topics})
		}
		if resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].Name < repos[j].Name })
	return repos, nil
}

// DefaultBranch returns repo's default branch. It works for a private repo too.
func (c *Client) DefaultBranch(ctx context.Context, repo string) (string, error) {
	r, _, err := c.rest.Repositories.Get(ctx, Org, repo)
	if err != nil {
		return "", fmt.Errorf("%s: read repo: %w", repo, err)
	}
	return r.GetDefaultBranch(), nil
}

// Release is a published release.
type Release struct {
	Tag string
	URL string
}

// LatestRelease returns repo's latest published release, which GitHub picks among those that
// aren't drafts or prereleases, and false if it has none.
func (c *Client) LatestRelease(ctx context.Context, repo string) (Release, bool, error) {
	r, _, err := c.rest.Repositories.GetLatestRelease(ctx, Org, repo)
	if isStatus(err, 404) {
		return Release{}, false, nil
	}
	if err != nil {
		return Release{}, false, fmt.Errorf("%s: read latest release: %w", repo, err)
	}
	return Release{Tag: r.GetTagName(), URL: r.GetHTMLURL()}, true, nil
}

// Published reports whether tag has a release that isn't a draft.
func (c *Client) Published(ctx context.Context, repo, tag string) (bool, error) {
	r, _, err := c.rest.Repositories.GetReleaseByTag(ctx, Org, repo, tag)
	if isStatus(err, 404) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: read the release of %s: %w", repo, tag, err)
	}
	return !r.GetDraft(), nil
}
