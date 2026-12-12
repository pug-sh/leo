package gh

import (
	"context"
	"fmt"
	"time"

	"github.com/shurcooL/githubv4"
)

// Tag is a tag and the commit it names. Time is its tagger's date for an annotated tag, which is
// when the tag was made, and otherwise its commit's committed date: a lightweight tag has no date
// of its own.
type Tag struct {
	Name   string
	Commit string
	Time   time.Time
}

type commitTarget struct {
	Oid           string
	CommittedDate time.Time
}

// Tags returns every tag of repo, in GitHub's order. A tag that doesn't name a commit is left out.
func (c *Client) Tags(ctx context.Context, repo string) ([]Tag, error) {
	var q struct {
		Repository struct {
			Refs struct {
				Nodes []struct {
					Name   string
					Target struct {
						Typename string       `graphql:"__typename"`
						Commit   commitTarget `graphql:"... on Commit"`
						Tag      struct {
							Tagger struct {
								Date time.Time
							}
							Target struct {
								Commit commitTarget `graphql:"... on Commit"`
							}
						} `graphql:"... on Tag"`
					}
				}
				PageInfo pageInfo
			} `graphql:"refs(refPrefix: \"refs/tags/\", first: 100, after: $cursor)"`
		} `graphql:"repository(owner: $owner, name: $name)"`
	}
	vars := map[string]any{"owner": githubv4.String(Org), "name": githubv4.String(repo), "cursor": (*githubv4.String)(nil)}
	var tags []Tag
	for {
		if err := c.gql.Query(ctx, &q, vars); err != nil {
			return nil, fmt.Errorf("%s: list tags: %w", repo, err)
		}
		for _, n := range q.Repository.Refs.Nodes {
			switch target := n.Target; target.Typename {
			case "Commit":
				tags = append(tags, Tag{Name: n.Name, Commit: target.Commit.Oid, Time: target.Commit.CommittedDate.UTC()})
			case "Tag":
				commit := target.Tag.Target.Commit
				if commit.Oid == "" {
					continue // a tag of a tag, a tree or a blob
				}
				made := target.Tag.Tagger.Date
				if made.IsZero() {
					made = commit.CommittedDate
				}
				tags = append(tags, Tag{Name: n.Name, Commit: commit.Oid, Time: made.UTC()})
			}
		}
		if !q.Repository.Refs.PageInfo.HasNextPage {
			return tags, nil
		}
		vars["cursor"] = cursor(q.Repository.Refs.PageInfo)
	}
}
