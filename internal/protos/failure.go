package protos

import (
	"context"
	"fmt"
	"strings"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/syncpr"
)

const failureTitle = "Proto sync failed"

// Failure is a sync that failed for one SDK.
type Failure struct {
	Repo   string
	BSR    BSRCommit
	What   string
	Detail string
	RunURL string
}

func failures(repo string) syncpr.Failures {
	return syncpr.Failures{Repo: repo, Title: failureTitle, Marker: gh.MarkerProtosFailed, Labels: []gh.Label{gh.LabelProtos}}
}

// ReportFailure opens or updates the SDK's sync failure issue. If someone closed the last one,
// only a failure at a newer pug commit opens another.
func ReportFailure(ctx context.Context, c *gh.Client, f Failure) error {
	return failures(f.Repo).Report(ctx, c, f.BSR.Commit, failureSummary(f), f.RunURL, f.Detail)
}

// CloseFailures closes the SDK's open sync failure issues.
func CloseFailures(ctx context.Context, c *gh.Client, repo, comment string) error {
	return failures(repo).Close(ctx, c, comment)
}

func failureSummary(f Failure) string {
	summary := fmt.Sprintf("Syncing protos to `%s` failed: %s.", f.BSR.Short(), f.What)
	if f.BSR.SourceControlURL != "" {
		summary += fmt.Sprintf(" The protos come from pug's [%s](%s).", pugCommit(f.BSR), f.BSR.SourceControlURL)
	}
	return summary
}

// pugCommit is the short pug commit a BSR commit came from.
func pugCommit(b BSRCommit) string {
	sha := b.SourceControlURL[strings.LastIndex(b.SourceControlURL, "/")+1:]
	return "commit " + sha[:min(8, len(sha))]
}
