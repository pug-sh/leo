// Package devices keeps pug's device-name tables, which pug's generator builds from Google's list
// of Play-certified devices and from AppleDB, in step with those lists through one pull request.
package devices

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/git"
	"github.com/pug-sh/leo/internal/syncpr"
)

const (
	Repo       = "pug"
	syncBranch = "leo/device-names"

	prTitle = "Sync device names"
)

var failures = syncpr.Failures{Repo: Repo, Title: "Device names sync failed", Marker: gh.MarkerDevicesFailed, Labels: []gh.Label{gh.LabelDevices}}

// Input is what devices.yml's push job hands Leo.
type Input struct {
	// Branch is pug's default branch, and Base the commit of it that the generate job ran on.
	Branch string
	Base   string
	// Dir is a checkout of Base, which Patch, the generate job's diff, applies to. Log is the end
	// of the job's log, with the generator's output.
	Dir      string
	Patch    string
	Log      string
	Generate string
	RunURL   string
}

// Run turns the generate job's diff into a commit on leo/device-names and a pull request, closes
// that pull request once main has the same tables, or reports why it can't.
func Run(ctx context.Context, c *gh.Client, in Input) error {
	// The generate job could be made to report anything, and Base ends up in links.
	if !isCommit(in.Base) {
		in.Base = ""
	}
	switch in.Generate {
	case "success":
		if in.Base == "" {
			return report(ctx, c, in, "the generate job didn't name pug's commit", "")
		}
	case "skipped":
		c.Logf("%s: the generate job was skipped", Repo)
		return nil
	case "cancelled":
		// The push job doesn't run once the run is cancelled, so the generate job hit its time limit.
		return report(ctx, c, in, "the generate job was cancelled", syncpr.LogTail(in.Log, "generate"))
	default:
		return report(ctx, c, in, "the generate job failed", syncpr.LogTail(in.Log, "generate"))
	}
	if err := push(ctx, c, in); err != nil {
		return errors.Join(err, report(ctx, c, in, "I couldn't push the tables", err.Error()))
	}
	return nil
}

func push(ctx context.Context, c *gh.Client, in Input) error {
	changes, err := syncpr.Apply(ctx, in.Dir, in.Patch, vet)
	if err != nil {
		return err
	}
	// The pull request's CI compiles the tables, so they may hold data but no code.
	for _, ch := range changes {
		if !dataOnly(ch.Content) {
			return fmt.Errorf("the generate job wrote %s, which holds more than `package devicenames`, one string constant and plain comments", ch.Path)
		}
	}
	read := func(blob string) ([]byte, error) { return git.Run(ctx, in.Dir, "cat-file", "blob", blob) }
	main, next, err := staged(ctx, in.Dir)
	if err != nil {
		return err
	}

	b := syncpr.Branch{Repo: Repo, Name: syncBranch, Base: in.Branch, Labels: []gh.Label{gh.LabelDevices}}
	synced := fmt.Sprintf("The sync worked at pug's %s, so I'm closing this.", pugCommit(in.Base))
	pr, err := c.OpenPR(ctx, Repo, syncBranch)
	if err != nil {
		return err
	}
	same, err := sameCode(main, next, read, read)
	if err != nil {
		return err
	}
	if same {
		if len(changes) == 0 {
			c.Logf("%s: the generate job changed nothing", Repo)
		} else {
			c.Logf("%s: the generate job changed only the tables' comments", Repo)
		}
		if err := failures.Close(ctx, c, synced); err != nil {
			return err
		}
		return b.Settle(ctx, c, pr, fmt.Sprintf("%s has the same tables now, so I'm closing this.", in.Branch))
	}

	log, _ := os.ReadFile(in.Log)
	src := readSources(log)
	tip, err := c.Branch(ctx, Repo, syncBranch)
	if err != nil {
		return err
	}
	if tip != "" {
		// A table's header names the AppleDB commit it came from, which moves far more often than
		// the devices do, so moving the branch for it alone would only rerun pug's CI.
		same, err := branchHas(ctx, c, tip, next, read)
		if err != nil {
			return err
		}
		if same {
			shown, err := b.Shown(ctx, c, pr, tip)
			if err != nil {
				return err
			}
			if shown {
				c.Logf("%s: %s already has these tables", Repo, syncBranch)
				return failures.Close(ctx, c, synced)
			}
		}
		others, err := c.CommitsByOthers(ctx, Repo, in.Branch, syncBranch)
		if err != nil {
			return err
		}
		if others {
			key, err := digest(next, read)
			if err != nil {
				return err
			}
			return b.LeaveAlone(ctx, c, pr, gh.MarkerDevicesLocked, key, lockedComment(src))
		}
	}

	counts, err := lineCounts(ctx, in.Dir)
	if err != nil {
		return err
	}
	update := syncpr.Update{
		Parent: in.Base, Changes: changes, Message: commitMessage(src),
		Title: prTitle, Body: prBody(src, changes, counts), Tip: tip, PR: pr,
	}
	if err := b.Publish(ctx, c, update); err != nil {
		return err
	}
	return failures.Close(ctx, c, synced)
}

// staged returns the tables of the checkout in dir, and the tables once its staged changes apply.
func staged(ctx context.Context, dir string) (tables, tables, error) {
	main, err := tablesAt(ctx, dir, "HEAD")
	if err != nil {
		return nil, nil, err
	}
	tree, err := git.Run(ctx, dir, "write-tree")
	if err != nil {
		return nil, nil, err
	}
	next, err := tablesAt(ctx, dir, strings.TrimSpace(string(tree)))
	return main, next, err
}

// branchHas reports whether the branch at tip has the tables next, apart from their comments.
func branchHas(ctx context.Context, c *gh.Client, tip string, next tables, read func(blob string) ([]byte, error)) (bool, error) {
	files, err := c.Files(ctx, Repo, tip, Dir)
	if err != nil {
		return false, err
	}
	maps.DeleteFunc(files, func(p, _ string) bool { return !isTable(p) })
	return sameCode(next, files, read, func(blob string) ([]byte, error) { return c.Blob(ctx, Repo, blob) })
}

// report opens or updates the failure issue for the pug commit the run worked from.
func report(ctx context.Context, c *gh.Client, in Input, what, detail string) error {
	base := in.Base
	if base == "" {
		// Without a valid base, main's tip stands in for the commit the generate job checked out.
		tip, err := c.Branch(ctx, Repo, in.Branch)
		if err != nil {
			return err
		}
		if tip == "" {
			return fmt.Errorf("%s has no branch %s", Repo, in.Branch)
		}
		base = tip
	}
	summary := fmt.Sprintf("Syncing device names at pug's %s failed: %s.", pugCommit(base), what)
	return failures.Report(ctx, c, base, summary, in.RunURL, detail)
}

func prBody(src sources, changes []gh.Change, counts map[string][2]int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Regenerates the device-name tables with `make device-names`, from %s and %s.\n\n", src.googleText(true), src.appleDBText(true))
	b.WriteString("**Changed tables**\n\n")
	for _, ch := range changes {
		n := counts[ch.Path]
		fmt.Fprintf(&b, "- `%s`: %s\n", ch.Path, lineChanges(n[0], n[1]))
	}
	b.WriteString("\nA renamed device shows as a changed line. I'll update this branch when the lists change again.")
	return b.String()
}

func commitMessage(src sources) string {
	return fmt.Sprintf("%s\n\nFrom %s and %s.\n", prTitle, src.googleText(false), src.appleDBText(false))
}

func lockedComment(src sources) string {
	return fmt.Sprintf("`make device-names` now gives other tables, from %s and %s, but this branch has commits from someone else, so I've left it alone. "+
		"Run it here to catch up, or close this and delete the branch, and I'll open a fresh one.",
		src.googleText(true), src.appleDBText(true))
}

func pugCommit(sha string) string {
	return fmt.Sprintf("[commit %s](https://github.com/%s/%s/commit/%s)", gh.Short(sha), gh.Org, Repo, sha)
}

func lineChanges(added, removed int) string {
	switch {
	case added > 0 && removed > 0:
		return fmt.Sprintf("%s added, %d removed", lines(added), removed)
	case added > 0:
		return lines(added) + " added"
	case removed > 0:
		return lines(removed) + " removed"
	}
	return "changed"
}

func lines(n int) string {
	if n == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", n)
}
