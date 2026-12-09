package gh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/go-github/v93/github"
)

// CapturePrefix starts the name of every artifact holding an SDK check's capture: pug's
// sdk-check-finish action names one sdk-capture-<sdk>-<version> only for a release or backfill
// run that passed.
const CapturePrefix = "sdk-capture-"

// Artifact is a workflow artifact and the run that uploaded it.
type Artifact struct {
	ID   int64
	Name string
	// Size is the zip's, as GitHub lists it.
	Size  int64
	RunID int64
	// Event is what started the run, and HeadBranch and HeadSHA what it ran on: for a tag's push,
	// the tag and its commit.
	Event, HeadBranch, HeadSHA string
	// FromFork is set for a run of a fork's code, such as a pull request's from a fork, and for a
	// run that doesn't say whose code it ran.
	FromFork bool
}

// CaptureArtifacts lists repo's unexpired capture artifacts, in GitHub's order, newest first, each
// with what its run ran on.
func (c *Client) CaptureArtifacts(ctx context.Context, repo string) ([]Artifact, error) {
	opts := &github.ListArtifactsOptions{ListOptions: github.ListOptions{PerPage: 100}}
	runs := map[int64]*github.WorkflowRun{}
	var arts []Artifact
	for {
		page, resp, err := c.rest.Actions.ListArtifacts(ctx, Org, repo, opts)
		if err != nil {
			return nil, fmt.Errorf("%s: list artifacts: %w", repo, err)
		}
		for _, a := range page.Artifacts {
			if a.GetExpired() || !strings.HasPrefix(a.GetName(), CapturePrefix) {
				continue
			}
			id := a.GetWorkflowRun().GetID()
			run, ok := runs[id]
			if !ok {
				if run, _, err = c.rest.Actions.GetWorkflowRunByID(ctx, Org, repo, id); err != nil {
					return nil, fmt.Errorf("%s: read run %d: %w", repo, id, err)
				}
				runs[id] = run
			}
			own := run.GetRepository().GetID()
			arts = append(arts, Artifact{
				ID: a.GetID(), Name: a.GetName(), Size: a.GetSizeInBytes(), RunID: id,
				Event: run.GetEvent(), HeadBranch: run.GetHeadBranch(), HeadSHA: run.GetHeadSHA(),
				FromFork: own == 0 || run.GetHeadRepository().GetID() != own,
			})
		}
		if resp.NextPage == 0 {
			return arts, nil
		}
		opts.Page = resp.NextPage
	}
}

// ErrArtifactTooLarge is DownloadArtifact's answer for a zip over its limit.
var ErrArtifactTooLarge = errors.New("the artifact's zip is over its limit")

// storage fetches an artifact's zip from where GitHub redirects to. It's a client of its own,
// without Leo's token, which is for GitHub alone.
var storage = &http.Client{Timeout: 2 * time.Minute}

// DownloadArtifact returns the zip of repo's artifact id, if it's at most limit bytes.
func (c *Client) DownloadArtifact(ctx context.Context, repo string, id, limit int64) ([]byte, error) {
	loc, _, err := c.rest.Actions.DownloadArtifact(ctx, Org, repo, id, 1)
	if err != nil {
		return nil, fmt.Errorf("%s: download artifact %d: %w", repo, id, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%s: download artifact %d: %w", repo, id, err)
	}
	resp, err := storage.Do(req)
	if err != nil {
		// The URL is signed, so it stays out of what Leo reports.
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s: download artifact %d from storage: %w", repo, id, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: download artifact %d from storage: %s", repo, id, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%s: download artifact %d from storage: %w", repo, id, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: artifact %d: %w", repo, id, ErrArtifactTooLarge)
	}
	return data, nil
}
