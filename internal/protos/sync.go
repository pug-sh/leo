package protos

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/git"
	"github.com/pug-sh/leo/internal/syncpr"
)

// SyncInput is what sync.yml's push job hands Leo for one SDK.
type SyncInput struct {
	Repo string
	// Branch is the SDK's default branch, and Base the commit of it that the codegen job ran on.
	Branch string
	Base   string
	// Dir is a checkout of Base, which Patch, the codegen job's diff, applies to.
	Dir     string
	Patch   string
	Log     string
	BSR     BSRCommit
	Codegen string
	RunURL  string
}

// Sync turns the codegen job's diff into a commit on leo/sync-protos and a pull request, or
// reports why it can't.
func Sync(ctx context.Context, c *gh.Client, in SyncInput) error {
	switch in.Codegen {
	case "success":
	case "skipped":
		c.Logf("%s: the codegen job was skipped", in.Repo)
		return nil
	default:
		what := "the codegen job failed"
		if in.Codegen == "cancelled" {
			// The push job doesn't run once the run is cancelled, so the codegen job hit its time limit.
			what = "the codegen job was cancelled"
		}
		return ReportFailure(ctx, c, Failure{
			Repo: in.Repo, BSR: in.BSR, What: what, Detail: syncpr.LogTail(in.Log, "codegen"), RunURL: in.RunURL,
		})
	}
	if err := push(ctx, c, in); err != nil {
		failure := Failure{Repo: in.Repo, BSR: in.BSR, What: "I couldn't push the sync", Detail: err.Error(), RunURL: in.RunURL}
		return errors.Join(err, ReportFailure(ctx, c, failure))
	}
	return nil
}

func push(ctx context.Context, c *gh.Client, in SyncInput) error {
	changes, err := applyPatch(ctx, in.Dir, in.Patch)
	if err != nil {
		return err
	}
	synced := fmt.Sprintf("Synced to `%s`, so I'm closing this.", in.BSR.Short())
	if len(changes) == 0 {
		c.Logf("%s: the codegen job changed nothing", in.Repo)
		return CloseFailures(ctx, c, in.Repo, synced)
	}

	b := syncpr.Branch{Repo: in.Repo, Name: gh.SyncBranch, Base: in.Branch, Labels: []gh.Label{gh.LabelProtos}}
	pr, err := c.OpenPR(ctx, in.Repo, gh.SyncBranch)
	if err != nil {
		return err
	}
	tip, err := c.Branch(ctx, in.Repo, gh.SyncBranch)
	if err != nil {
		return err
	}
	if tip != "" {
		others, err := c.CommitsByOthers(ctx, in.Repo, in.Branch, gh.SyncBranch)
		if err != nil {
			return err
		}
		if others {
			return b.LeaveAlone(ctx, c, pr, gh.MarkerProtosLocked, in.BSR.Commit, lockedComment(in.BSR))
		}
		// pug mints a BSR commit on every push, so a new commit usually carries protos the branch
		// already has. Moving the branch for nothing but a new pin would rerun the SDK's CI.
		same, err := sameProtos(ctx, c, in, tip)
		if err != nil {
			return err
		}
		if same {
			shown, err := b.Shown(ctx, c, pr, tip)
			if err != nil {
				return err
			}
			if shown {
				c.Logf("%s: %s already has these protos", in.Repo, gh.SyncBranch)
				return CloseFailures(ctx, c, in.Repo, synced)
			}
		}
		if pr == nil {
			closed, merged, err := c.LastClosedPR(ctx, in.Repo, gh.SyncBranch)
			if err != nil {
				return err
			}
			// Replacing the branch closes its pull request too, at the old tip.
			if args, _ := gh.ParseMarker(closedBody(closed), gh.MarkerProtos); closed != nil && !merged && closed.HeadSHA == tip && len(args) > 0 && args[0] == in.BSR.Commit {
				c.Logf("%s: someone closed #%d, the sync to %s, so I've left it closed", in.Repo, closed.Number, in.BSR.Short())
				return nil
			}
		}
	}

	update := syncpr.Update{
		Parent: in.Base, Changes: changes, Message: commitMessage(in.BSR),
		Title: PRTitle(in.BSR), Body: PRBody(in.BSR, changes), Tip: tip, PR: pr,
	}
	if err := b.Publish(ctx, c, update); err != nil {
		return err
	}
	return CloseFailures(ctx, c, in.Repo, synced)
}

// sameProtos reports whether the branch at tip already has the proto/ that the codegen job made,
// comparing the tree git computes for the staged proto/ with the branch's.
func sameProtos(ctx context.Context, c *gh.Client, in SyncInput, tip string) (bool, error) {
	local, err := git.Run(ctx, in.Dir, "write-tree", "--prefix=proto/")
	if err != nil {
		return false, err
	}
	remote, err := c.SubtreeSHA(ctx, in.Repo, tip, "proto")
	if err != nil {
		return false, err
	}
	return remote != "" && strings.TrimSpace(string(local)) == remote, nil
}

func closedBody(pr *gh.PR) string {
	if pr == nil {
		return ""
	}
	return pr.Body
}

func lockedComment(b BSRCommit) string {
	return fmt.Sprintf("pug's protos moved to `%s` with its [%s](%s), but this branch has commits from someone else, so I've left it alone. "+
		"Run `make sync-protos` and the codegen here to catch up, or close this and delete the branch, and I'll open a fresh one.",
		b.Short(), pugCommit(b), b.SourceControlURL)
}

func PRTitle(b BSRCommit) string { return "Sync protos to " + b.Short() }

func PRBody(b BSRCommit, changes []gh.Change) string {
	var protos []string
	generated := 0
	for _, ch := range changes {
		if !strings.HasPrefix(ch.Path, "proto/") {
			generated++
			continue
		}
		line := "- `" + ch.Path + "`"
		if ch.Deleted {
			line += " (removed)"
		}
		protos = append(protos, line)
	}
	var s strings.Builder
	fmt.Fprintf(&s, "Syncs `proto/` to `%s:%s`, from pug's [%s](%s), and regenerates the code.\n\n", Module, b.Commit, pugCommit(b), b.SourceControlURL)
	if len(protos) > 0 {
		fmt.Fprintf(&s, "**Changed protos**\n\n%s\n\n", strings.Join(protos, "\n"))
	}
	if generated > 0 {
		fmt.Fprintf(&s, "With them, %d other files changed: the Makefile's pin and the generated code.\n\n", generated)
	}
	s.WriteString("I'll update this branch when pug's protos change again.\n\n")
	s.WriteString(gh.Marker(gh.MarkerProtos, b.Commit))
	return s.String()
}

func commitMessage(b BSRCommit) string {
	return fmt.Sprintf("Sync protos to %s\n\n%s:%s, from %s.\n", b.Short(), Module, b.Commit, b.SourceControlURL)
}

// applyPatch stages the codegen job's diff in dir and returns what it changes. The codegen job ran
// third-party code, so the diff may not touch .github/.
func applyPatch(ctx context.Context, dir, patch string) ([]gh.Change, error) {
	return syncpr.Apply(ctx, dir, patch, func(ch gh.Change) error {
		if strings.HasPrefix(ch.Path, ".github/") {
			return fmt.Errorf("the codegen job changed %s, which a proto sync never does", ch.Path)
		}
		return nil
	})
}
