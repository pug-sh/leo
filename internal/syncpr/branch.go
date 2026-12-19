// Package syncpr keeps a sync's pull request: Leo's commits on a fixed branch, made through the
// API so GitHub signs them, the pull request from that branch, and an issue while the sync fails.
package syncpr

import (
	"context"
	"errors"
	"fmt"

	"github.com/pug-sh/leo/internal/gh"
)

// Branch is the branch Leo pushes a sync to, in Repo, and Base, the branch its pull request
// merges into. Labels go on the pull request, besides Leo's own.
type Branch struct {
	Repo   string
	Name   string
	Base   string
	Labels []gh.Label
}

// Update is a commit for the branch and the pull request that shows it.
type Update struct {
	// Parent is the commit of the base branch that Changes apply to.
	Parent  string
	Changes []gh.Change
	// Check, if set, reads the new tree back before it's committed, and stops the update with an
	// error. A dry run makes no tree, so it has nothing to check.
	Check   func(ctx context.Context, tree string) error
	Message string
	Title   string
	Body    string
	// Tip is the branch's commit, or "" if it doesn't exist, and PR its open pull request.
	Tip string
	PR  *gh.PR
}

// Publish commits the update on top of its parent, points the branch at the commit, and opens or
// updates the branch's pull request. A branch that can't move past the base branch's workflow
// changes is replaced, and its old pull request links the new one.
func (b Branch) Publish(ctx context.Context, c *gh.Client, u Update) error {
	// The parent comes from the job that made the changes, which could name any commit, even a
	// fork's pull request head. One off the base branch would bring changes nobody vetted into Leo's
	// branch, whose CI runs with secrets.
	on, err := c.OnBranch(ctx, b.Repo, u.Parent, b.Base)
	if err != nil {
		return err
	}
	if !on {
		return fmt.Errorf("%s: %s isn't on %s, so I won't commit on top of it", b.Repo, gh.Short(u.Parent), b.Base)
	}
	baseTree, err := c.CommitTree(ctx, b.Repo, u.Parent)
	if err != nil {
		return err
	}
	tree, err := c.CreateTree(ctx, b.Repo, baseTree, u.Changes)
	if err != nil {
		return err
	}
	if u.Check != nil && tree != "" {
		if err := u.Check(ctx, tree); err != nil {
			return err
		}
	}
	sha, err := c.CreateCommit(ctx, b.Repo, u.Message, tree, u.Parent)
	if err != nil {
		return err
	}

	pr, replaced := u.PR, 0
	if u.Tip == "" {
		err = c.CreateBranch(ctx, b.Repo, b.Name, sha)
	} else {
		// A sync can work for minutes after it checked whose commits the branch has, and forcing the
		// branch would drop any that someone pushed since.
		var tip string
		if tip, err = c.Branch(ctx, b.Repo, b.Name); err != nil {
			return err
		}
		if tip != u.Tip {
			return fmt.Errorf("%s: %s changed while I worked, so I've left it alone", b.Repo, b.Name)
		}
		err = c.ForceBranch(ctx, b.Repo, b.Name, sha)
		if errors.Is(err, gh.ErrWorkflowRefused) {
			if pr != nil && pr.Author != gh.BotLogin {
				return fmt.Errorf("%s: %s changed .github/workflows/ since %s's base, and replacing the branch would close #%d, which someone else opened: close it to resume syncing", b.Repo, b.Base, b.Name, pr.Number)
			}
			// Deleting the branch closes its pull request; a fresh branch carries no workflow changes.
			c.Logf("%s: %s changed .github/workflows/ since %s's base, so I'm replacing the branch", b.Repo, b.Base, b.Name)
			if err = c.DeleteBranch(ctx, b.Repo, b.Name); err == nil {
				if pr != nil {
					replaced, pr = pr.Number, nil
				}
				err = c.CreateBranch(ctx, b.Repo, b.Name, sha)
			}
		}
	}
	if err != nil {
		return err
	}
	return b.ensurePR(ctx, c, pr, u.Title, u.Body, replaced)
}

func (b Branch) ensurePR(ctx context.Context, c *gh.Client, pr *gh.PR, title, body string, replaced int) error {
	if pr != nil {
		// Someone else may open the pull request from Leo's branch, and Leo edits only its own.
		if pr.Author != gh.BotLogin || pr.Title == title && pr.Body == body {
			return nil
		}
		return c.EditPR(ctx, b.Repo, pr.Number, title, body)
	}
	number, err := c.CreatePR(ctx, b.Repo, title, body, b.Name, b.Base, append([]gh.Label{gh.LabelSync}, b.Labels...)...)
	if err != nil || replaced == 0 {
		return err
	}
	successor := fmt.Sprintf("#%d", number)
	if number == 0 {
		successor = "the new pull request"
	}
	return c.Comment(ctx, b.Repo, replaced, fmt.Sprintf("Replaced by %s: %s changed .github/workflows/ since this branch's base, and I can't move a branch past workflow changes.", successor, b.Base))
}

// Shown reports whether a pull request shows the branch at tip: pr, the branch's open one, or the
// last one, if someone closed it at tip without merging. A run that failed between moving the
// branch and opening its pull request leaves neither.
func (b Branch) Shown(ctx context.Context, c *gh.Client, pr *gh.PR, tip string) (bool, error) {
	if pr != nil {
		return true, nil
	}
	closed, merged, err := c.LastClosedPR(ctx, b.Repo, b.Name)
	if err != nil || closed == nil || merged || closed.HeadSHA != tip {
		return false, err
	}
	c.Logf("%s: someone closed #%d at %s, so I've left it closed", b.Repo, closed.Number, gh.Short(tip))
	return true, nil
}

// LeaveAlone is what Leo does instead of pushing to a branch that someone else has committed to:
// it comments text on the branch's pull request, once for each key. With no pull request open,
// the sync can't go on until someone deletes the branch, so that's an error.
func (b Branch) LeaveAlone(ctx context.Context, c *gh.Client, pr *gh.PR, marker, key, text string) error {
	if pr == nil {
		return fmt.Errorf("%s: %s has commits from someone else and no open pull request: delete the branch to resume syncing", b.Repo, b.Name)
	}
	done, err := c.LeoCommented(ctx, b.Repo, pr.Number, marker, key)
	if err != nil {
		return err
	}
	if done {
		c.Logf("%s: %s has commits from someone else, so I've left it alone, as I said on #%d", b.Repo, b.Name, pr.Number)
		return nil
	}
	return c.Comment(ctx, b.Repo, pr.Number, text+"\n\n"+gh.Marker(marker, key))
}

// Settle closes pr, the branch's pull request, and deletes the branch, since the base branch or
// another pull request has what it syncs. It leaves a pull request that someone else opened, and
// a branch with someone else's commits, and does nothing without a pull request.
func (b Branch) Settle(ctx context.Context, c *gh.Client, pr *gh.PR, comment string) error {
	if pr == nil {
		return nil
	}
	if pr.Author != gh.BotLogin {
		c.Logf("%s: someone else opened #%d, so I've left it open", b.Repo, pr.Number)
		return nil
	}
	others, err := c.CommitsByOthers(ctx, b.Repo, b.Base, b.Name)
	if err != nil {
		return err
	}
	if others {
		c.Logf("%s: #%d has commits from someone else, so I've left it open", b.Repo, pr.Number)
		return nil
	}
	if err := c.ClosePR(ctx, b.Repo, pr.Number, comment); err != nil {
		return err
	}
	return c.DeleteBranch(ctx, b.Repo, b.Name)
}
