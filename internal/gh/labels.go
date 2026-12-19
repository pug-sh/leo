package gh

import (
	"context"
	"strings"

	"github.com/google/go-github/v93/github"
)

type Label struct {
	Name        string
	Color       string
	Description string
}

var (
	LabelLeo        = Label{"leo", "f9d0c4", "Opened by Leo"}
	LabelSync       = Label{"sync", "0e8a16", "Leo keeps this in step with its source"}
	LabelSyncFailed = Label{"sync failed", "d73a4a", "One of Leo's syncs is failing"}
	LabelProtos     = Label{"protos", "1d76db", "Protobuf definitions and the code generated from them"}
	LabelDevices    = Label{"devices", "5319e7", "Device names"}
	LabelDocs       = Label{"docs", "0075ca", "SDK versions in the docs"}
	LabelCompat     = Label{"compatibility", "bfd4f2", "SDK compatibility data"}
	LabelTwemoji    = Label{"twemoji", "fbca04", "Twemoji pictures"}
	LabelRelease    = Label{"release", "c2e0c6", "A release to tag or publish"}
	LabelSecurity   = Label{"security", "b60205", "A security advisory"}
	LabelHygiene    = Label{"repo hygiene", "ededed", "Repo settings that need fixing"}
)

func labeled(labels []Label) string {
	names := make([]string, len(labels))
	for i, l := range labels {
		names[i] = l.Name
	}
	return " labeled " + strings.Join(names, ", ")
}

func withLeo(labels []Label) []Label {
	return append([]Label{LabelLeo}, labels...)
}

// ensureLabels creates the labels repo lacks and returns the names of those it has. GitHub would
// make a missing one itself, but with no color or description. A label is no reason to leave an
// issue or pull request unopened, so a failure is only a warning.
func (c *Client) ensureLabels(ctx context.Context, repo string, labels []Label) []string {
	names := make([]string, 0, len(labels))
	for _, l := range labels {
		key := repo + "/" + l.Name
		if !c.labels[key] {
			_, _, err := c.rest.Issues.CreateLabel(ctx, Org, repo, github.CreateIssueLabelRequest{Name: l.Name, Color: &l.Color, Description: &l.Description})
			if err != nil && !isStatus(err, 422) {
				c.Warnf("%s: create label %q: %v", repo, l.Name, err)
				continue
			}
			c.labels[key] = true
		}
		names = append(names, l.Name)
	}
	return names
}
