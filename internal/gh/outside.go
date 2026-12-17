package gh

import (
	"context"
	"fmt"

	"github.com/google/go-github/v93/github"
)

// Outside reads a public repo that isn't pug-sh's. It can't write, since Leo changes only pug-sh's
// repos.
type Outside struct {
	client      *Client
	owner, repo string
}

func (c *Client) Outside(owner, repo string) Outside { return Outside{c, owner, repo} }

func (o Outside) String() string { return repoLabel(o.owner, o.repo) }

// Releases lists the repo's published releases, without its prereleases.
func (o Outside) Releases(ctx context.Context) ([]Release, error) {
	opts := &github.ListOptions{PerPage: 100}
	var releases []Release
	for {
		page, resp, err := o.client.rest.Repositories.ListReleases(ctx, o.owner, o.repo, opts)
		if err != nil {
			return nil, fmt.Errorf("%s: list releases: %w", o, err)
		}
		for _, r := range page {
			if !r.GetDraft() && !r.GetPrerelease() {
				releases = append(releases, Release{Tag: r.GetTagName(), URL: r.GetHTMLURL()})
			}
		}
		if resp.NextPage == 0 {
			return releases, nil
		}
		opts.Page = resp.NextPage
	}
}

// TagCommit returns the commit that tag names, whether it's annotated or lightweight. GitHub finds
// an annotated one by its whole ref alone.
func (o Outside) TagCommit(ctx context.Context, tag string) (string, error) {
	sha, _, err := o.client.rest.Repositories.GetCommitSHA1(ctx, o.owner, o.repo, "refs/tags/"+tag, "")
	if err != nil {
		return "", fmt.Errorf("%s: read the commit of %s: %w", o, tag, err)
	}
	return sha, nil
}

// Dir lists what's right in dir at commit, without what's below it. It fails if there's no such
// directory.
func (o Outside) Dir(ctx context.Context, commit, dir string) ([]TreeEntry, error) {
	at, _, err := o.client.rest.Git.GetCommit(ctx, o.owner, o.repo, commit)
	if err != nil {
		return nil, fmt.Errorf("%s: read commit %s: %w", o, Short(commit), err)
	}
	tree, err := o.client.subtree(ctx, o.owner, o.repo, at.GetTree().GetSHA(), dir)
	if err != nil {
		return nil, err
	}
	if tree == "" {
		return nil, fmt.Errorf("%s: no directory %s at %s", o, dir, Short(commit))
	}
	return o.client.tree(ctx, o.owner, o.repo, tree, false)
}

func (o Outside) Blob(ctx context.Context, sha string) ([]byte, error) {
	data, _, err := o.client.rest.Git.GetBlobRaw(ctx, o.owner, o.repo, sha)
	if err != nil {
		return nil, fmt.Errorf("%s: read blob %s: %w", o, Short(sha), err)
	}
	return data, nil
}
