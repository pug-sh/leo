// Package twemoji keeps the app's emoji pictures, which are copies of Twemoji's, at Twemoji's
// newest release through one pull request.
package twemoji

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/release"
	"github.com/pug-sh/leo/internal/syncpr"
)

const (
	Repo       = "app"
	syncBranch = "leo/twemoji"

	// The maintained fork of Twitter's Twemoji, and its directory of SVGs.
	sourceOwner = "jdecked"
	sourceRepo  = "twemoji"
	sourceDir   = "assets/svg"
	sourceURL   = "https://github.com/" + sourceOwner + "/" + sourceRepo
)

var failures = syncpr.Failures{Repo: Repo, Title: "Twemoji sync failed", Marker: gh.MarkerTwemojiFailed, Labels: []gh.Label{gh.LabelTwemoji}}

// target is the release that Leo syncs to.
type target struct {
	gh.Release
	Commit string
}

func (t target) link() string { return fmt.Sprintf("Twemoji [%s](%s)", t.Tag, t.URL) }

// Run commits Twemoji's newest pictures to leo/twemoji and opens or updates a pull request, closes
// it once the app's main has them, or reports why it can't.
//
// Leo reads the release and writes the app through GitHub's API alone. No code of either runs, and
// neither is checked out, so this can run beside Leo's token. What the pictures hold is checked
// before they're committed.
func Run(ctx context.Context, c *gh.Client, runURL string) error {
	summary := "I couldn't find Twemoji's newest release."
	to, err := newest(ctx, c)
	if err == nil {
		summary = fmt.Sprintf("Syncing the app's emoji pictures to %s failed.", to.link())
		err = sync(ctx, c, to)
	}
	if err != nil {
		// Keyed by the error, so that a person's close holds until a sync fails another way.
		key := sha256.Sum256([]byte(err.Error()))
		return errors.Join(err, failures.Report(ctx, c, hex.EncodeToString(key[:8]), summary, runURL, err.Error()))
	}
	return nil
}

// newest returns Twemoji's highest release, whatever GitHub calls the latest, which can be a fix
// for an older version. It leaves out a tag with more than a version, such as v18.0.0-rc.1, since
// that's a prerelease even if nobody marked it as one.
func newest(ctx context.Context, c *gh.Client) (target, error) {
	source := c.Outside(sourceOwner, sourceRepo)
	releases, err := source.Releases(ctx)
	if err != nil {
		return target{}, err
	}
	releases = slices.DeleteFunc(releases, func(r gh.Release) bool { return !versionRE.MatchString(r.Tag) })
	tags := make([]string, len(releases))
	for i, r := range releases {
		tags[i] = r.Tag
	}
	tag, ok := release.Latest(tags)
	if !ok {
		return target{}, fmt.Errorf("%s has no release", source)
	}
	commit, err := source.TagCommit(ctx, tag)
	if err != nil {
		return target{}, err
	}
	return target{Release: releases[slices.Index(tags, tag)], Commit: commit}, nil
}

func sync(ctx context.Context, c *gh.Client, to target) error {
	base, err := c.DefaultBranch(ctx, Repo)
	if err != nil {
		return err
	}
	tip, err := c.Branch(ctx, Repo, base)
	if err != nil {
		return err
	}
	if tip == "" {
		return fmt.Errorf("%s has no branch %s", Repo, base)
	}
	files, err := c.Outside(sourceOwner, sourceRepo).Dir(ctx, to.Commit, sourceDir)
	if err != nil {
		return err
	}
	want, err := pick(files)
	if err != nil {
		return fmt.Errorf("Twemoji %s: %w", to.Tag, err)
	}
	main, err := read(ctx, c, tip)
	if err != nil {
		return err
	}

	b := syncpr.Branch{Repo: Repo, Name: syncBranch, Base: base, Labels: []gh.Label{gh.LabelTwemoji}}
	worked := fmt.Sprintf("The sync worked at %s, so I'm closing this.", to.link())
	pr, err := c.OpenPR(ctx, Repo, syncBranch)
	if err != nil {
		return err
	}
	// This also refuses a tag that moved, even to a commit with the same pictures.
	notice, err := renamed(main.notice, to)
	if err != nil {
		return err
	}
	// Pictures are compared, not versions: a release can change none, and then the notice goes on
	// naming the one they came from.
	d, list := compare(main.pictures, want), listOf(want)
	if d.empty() && bytes.Equal(main.list, list) {
		c.Logf("%s: %s has %s's pictures", Repo, base, to.Tag)
		if err := failures.Close(ctx, c, worked); err != nil {
			return err
		}
		return b.Settle(ctx, c, pr, fmt.Sprintf("%s has these pictures now, so I'm closing this.", base))
	}
	next := state{pictures: map[string]string{}, list: list, notice: notice}
	for p, w := range want {
		next.pictures[p] = w.Blob
	}

	branchTip, err := c.Branch(ctx, Repo, syncBranch)
	if err != nil {
		return err
	}
	if branchTip != "" {
		on, err := read(ctx, c, branchTip)
		if err != nil {
			return err
		}
		if on.equal(next) {
			shown, err := b.Shown(ctx, c, pr, branchTip)
			if err != nil {
				return err
			}
			if shown {
				c.Logf("%s: %s already has %s's pictures", Repo, syncBranch, to.Tag)
				return failures.Close(ctx, c, worked)
			}
		}
		others, err := c.CommitsByOthers(ctx, Repo, base, syncBranch)
		if err != nil {
			return err
		}
		if others {
			return b.LeaveAlone(ctx, c, pr, gh.MarkerTwemojiLocked, to.Commit, lockedComment(to))
		}
	}

	changes, err := download(ctx, c, d, want)
	if err != nil {
		return fmt.Errorf("Twemoji %s: %w", to.Tag, err)
	}
	if !bytes.Equal(main.list, list) {
		changes = append(changes, gh.Change{Path: listFile, Mode: "100644", Content: list})
	}
	if !bytes.Equal(main.notice, notice) {
		changes = append(changes, gh.Change{Path: noticeFile, Mode: "100644", Content: notice})
	}
	update := syncpr.Update{
		Parent: tip, Changes: changes, Message: commitMessage(to, d),
		Title: title(to), Body: prBody(to, tip, d, want), Tip: branchTip, PR: pr,
		Check: func(ctx context.Context, tree string) error {
			wrote, err := picturesIn(ctx, c, tree)
			if err != nil {
				return err
			}
			if !maps.Equal(wrote, next.pictures) {
				return errors.New("GitHub holds other pictures than Twemoji's after my write, so I haven't committed them")
			}
			return nil
		},
	}
	if err := b.Publish(ctx, c, update); err != nil {
		return err
	}
	return failures.Close(ctx, c, worked)
}

// state is what the app holds at a commit: the blob of each picture, by its path below
// picturesDir, the list and the notice.
type state struct {
	pictures     map[string]string
	list, notice []byte
}

func (s state) equal(o state) bool {
	return maps.Equal(s.pictures, o.pictures) && bytes.Equal(s.list, o.list) && bytes.Equal(s.notice, o.notice)
}

func read(ctx context.Context, c *gh.Client, commit string) (state, error) {
	tree, err := c.CommitTree(ctx, Repo, commit)
	if err != nil {
		return state{}, err
	}
	var s state
	if s.pictures, err = picturesIn(ctx, c, tree); err != nil {
		return state{}, err
	}
	// If the app kept any of this elsewhere, writing it here would leave the app with two.
	for _, f := range []struct {
		path    string
		content *[]byte
	}{{listFile, &s.list}, {noticeFile, &s.notice}} {
		data, ok, err := c.FileAt(ctx, Repo, commit, f.path)
		if err != nil {
			return state{}, err
		}
		if !ok {
			return state{}, fmt.Errorf("%s has no %s at %s", Repo, f.path, gh.Short(commit))
		}
		*f.content = data
	}
	return s, nil
}

// picturesIn returns the blob of each picture in a tree of the app, by its path below picturesDir.
func picturesIn(ctx context.Context, c *gh.Client, tree string) (map[string]string, error) {
	dir, err := c.Subtree(ctx, Repo, tree, picturesDir)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, fmt.Errorf("%s has no %s in tree %s", Repo, picturesDir, gh.Short(tree))
	}
	entries, err := c.Tree(ctx, Repo, dir)
	if err != nil {
		return nil, err
	}
	pictures := map[string]string{}
	for _, e := range entries {
		if e.Type == "blob" && path.Ext(e.Path) == ".svg" {
			pictures[e.Path] = e.SHA
		}
	}
	return pictures, nil
}

// diff is what differs between the pictures the app has and the ones it should: the paths of those
// it lacks, has otherwise, and has beyond them, each sorted.
type diff struct {
	added, changed, removed []string
}

func (d diff) empty() bool { return len(d.added)+len(d.changed)+len(d.removed) == 0 }

func compare(have map[string]string, want map[string]picture) diff {
	var d diff
	for _, p := range slices.Sorted(maps.Keys(want)) {
		blob, ok := have[p]
		switch {
		case !ok:
			d.added = append(d.added, p)
		case blob != want[p].Blob:
			d.changed = append(d.changed, p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(have)) {
		if _, ok := want[p]; !ok {
			d.removed = append(d.removed, p)
		}
	}
	return d
}

// download returns the changes that make up d, with the release's pictures. It refuses them all if
// any does more than draw.
func download(ctx context.Context, c *gh.Client, d diff, want map[string]picture) ([]gh.Change, error) {
	source := c.Outside(sourceOwner, sourceRepo)
	content := map[string][]byte{}
	var changes []gh.Change
	var refused []error
	for _, p := range slices.Concat(d.added, d.changed) {
		w := want[p]
		if _, ok := content[w.Blob]; !ok {
			data, err := source.Blob(ctx, w.Blob)
			if err != nil {
				return nil, err
			}
			if err := onlyDraws(data); err != nil {
				refused = append(refused, fmt.Errorf("%s: %w", w.File, err))
			}
			content[w.Blob] = data
		}
		changes = append(changes, gh.Change{Path: picturesDir + "/" + p, Mode: "100644", Content: content[w.Blob]})
	}
	if len(refused) > 0 {
		return nil, fmt.Errorf("pictures that do more than draw: %d, such as %w", len(refused), refused[0])
	}
	for _, p := range d.removed {
		changes = append(changes, gh.Change{Path: picturesDir + "/" + p, Mode: "100644", Deleted: true})
	}
	return changes, nil
}

func title(to target) string { return "Sync Twemoji to " + to.Tag }

func commitMessage(to target, d diff) string {
	return fmt.Sprintf("%s\n\nFrom %s at %s. New: %d, changed: %d, removed: %d.\n",
		title(to), sourceURL, to.Commit, len(d.added), len(d.changed), len(d.removed))
}

// bodyLimit keeps a pull request's body, with the lines after its pictures, inside the 65,536
// characters that GitHub takes.
const bodyLimit = 60_000

// prBody shows each picture that changes, since a person merging them can't read an SVG's paths.
// main is the app's commit that has the pictures from before.
func prBody(to target, main string, d diff, want map[string]picture) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Moves the app's emoji pictures to %s, at commit [`%s`](%s/tree/%s/%s).\n\n", to.link(), gh.Short(to.Commit), sourceURL, to.Commit, sourceDir)
	after := func(p string) string {
		return fmt.Sprintf(`<img src="https://raw.githubusercontent.com/%s/%s/%s/%s/%s" width="24" alt="%s">`, sourceOwner, sourceRepo, to.Commit, sourceDir, want[p].File, stemOf(p))
	}
	before := func(p string) string {
		return fmt.Sprintf(`<img src="https://raw.githubusercontent.com/%s/%s/%s/%s/%s" width="24" alt="%s">`, gh.Org, Repo, main, picturesDir, p, stemOf(p))
	}
	section := func(heading, bullet string, paths []string, show func(p string) string) {
		if len(paths) == 0 {
			return
		}
		b.WriteString(heading + "\n\n")
		for i, p := range paths {
			line := bullet + show(p) + "\n"
			if b.Len()+len(line) > bodyLimit {
				fmt.Fprintf(&b, "%sand %d more\n", bullet, len(paths)-i)
				break
			}
			b.WriteString(line)
		}
		b.WriteString("\n")
	}
	section(fmt.Sprintf("**New: %d**", len(d.added)), "", d.added, after)
	section(fmt.Sprintf("**Changed: %d**, before and after", len(d.changed)), "- ", d.changed, func(p string) string {
		return before(p) + " " + after(p) + " `" + stemOf(p) + "`"
	})
	section(fmt.Sprintf("**Removed: %d**", len(d.removed)), "- ", d.removed, func(p string) string { return "`" + stemOf(p) + "`" })
	if d.empty() {
		fmt.Fprintf(&b, "No picture differs, only their list, `%s`.\n\n", listFile)
	}
	b.WriteString("The app's tests check the set. I'll update this branch when Twemoji's pictures change again.")
	return b.String()
}

func lockedComment(to target) string {
	return fmt.Sprintf("This branch doesn't have what %s needs, but it has commits from someone else, so I've left it alone. "+
		"Close this and delete the branch, and I'll open a fresh one.", to.link())
}
