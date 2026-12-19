// Package docs keeps what pug-sh/docs takes from the SDKs current, through one pull request: the
// SDK versions that it names, in its install snippets and examples, at each SDK's latest release,
// and the compatibility data file that its compatibility page reads.
package docs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/pug-sh/leo/internal/compat"
	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/release"
	"github.com/pug-sh/leo/internal/syncpr"
)

const (
	Repo       = "docs"
	syncBranch = "leo/sdk-versions"

	prTitle   = "Bump SDK versions in the docs"
	dataTitle = "Update SDK compatibility data in the docs"
)

// The failure issues go in Leo's own repo, which is public and on Inbox, since the fix is most
// often in leo.yaml. A collection that fails has an issue of its own, since the version bumps
// still go out without it.
var (
	failures       = syncpr.Failures{Repo: "leo", Title: "Docs version bump failed", Marker: gh.MarkerDocsFailed, Labels: []gh.Label{gh.LabelDocs}}
	compatFailures = syncpr.Failures{Repo: "leo", Title: "Compatibility data collection failed", Marker: gh.MarkerCompatFailed, Labels: []gh.Label{gh.LabelCompat}}
)

// versionRE is what stands in for {version} in a pin: a release version without its v.
const versionRE = `(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)`

// Bump is one SDK whose release the docs don't name yet.
type Bump struct {
	Repo    string
	Release gh.Release
	Version string
	// From are the versions the docs named, and Files the files that named them.
	From  []string
	Files []string
}

// Run opens or updates the pull request that bumps the docs to each SDK's latest release and
// carries the compatibility data, and closes it once the docs' main has both. It reports pins
// that the docs no longer have, and a collection that fails.
func Run(ctx context.Context, c *gh.Client, cfg *config.Config, ep compat.Endpoints, runURL string) error {
	repos := pinned(cfg)
	collects := cfg != nil && cfg.Compatibility != nil
	if len(repos) == 0 && !collects {
		return nil
	}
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

	latest := map[string]gh.Release{}
	for _, repo := range repos {
		rel, ok, err := c.LatestRelease(ctx, repo)
		if err != nil {
			return err
		}
		if !ok {
			c.Logf("%s: no release yet", repo)
			continue
		}
		if _, ok := release.Version(rel.Tag); !ok {
			c.Logf("%s: the latest release, %s, isn't a version", repo, rel.Tag)
			continue
		}
		latest[repo] = rel
	}

	files := map[string][]byte{}
	for _, repo := range repos {
		for _, p := range cfg.Repo(repo).Docs {
			if _, ok := files[p.File]; ok {
				continue
			}
			data, ok, err := c.FileAt(ctx, Repo, tip, p.File)
			if err != nil {
				return err
			}
			if ok {
				files[p.File] = data
			}
		}
	}
	next, bumps, missing := apply(cfg, repos, latest, files)

	var data *dataFile
	if collects {
		data = collectData(ctx, c, cfg, ep, base, tip)
		if data.onMain {
			files[data.path] = data.main
		}
		if data.next != nil {
			next[data.path] = data.next
		}
	}

	var problems error
	if len(missing) > 0 {
		problems = report(ctx, c, tip, missing, runURL)
	}
	if data != nil && data.err != nil {
		c.Warnf("%s: couldn't collect the compatibility data: %v", Repo, data.err)
		problems = errors.Join(problems, reportData(ctx, c, data.err, runURL))
	}
	err = publish(ctx, c, base, tip, files, next, bumps, data)
	if err == nil && len(missing) == 0 {
		err = failures.Close(ctx, c, fmt.Sprintf("The docs at %s have every pin again, so I'm closing this.", docsCommit(tip)))
	}
	if err == nil && data != nil && data.err == nil {
		err = compatFailures.Close(ctx, c, "The last run collected the compatibility data, so I'm closing this.")
	}
	return errors.Join(problems, err)
}

// dataFile is the compatibility data file's part of the pull request.
type dataFile struct {
	path string
	// main is main's copy, if onMain. next is the copy that the pull request carries, or nil if
	// it's main's, and changes describe next against main's copy, a line each.
	main    []byte
	onMain  bool
	next    []byte
	changes []string
	// err is why the collection failed, if it did.
	err error
	// unread is whether the copy on Leo's branch couldn't be read, and mainUnread whether main's
	// couldn't.
	unread, mainUnread bool
}

// unlisted is the change that the pull request lists for data it can't compare with main's.
const unlisted = "changes I can't list, since I can't read this data"

// collectData collects the compatibility data on top of the copy on Leo's branch, which has what
// Leo's last run collected, or on main's without one. If collecting fails, the data is the copy it
// would have collected on. A copy on main that can't be read fails the collection, and one on the
// branch that can't be read leaves main's to collect on: a bump then goes out without the branch's
// data, which the next run that collects reads again from the sources.
func collectData(ctx context.Context, c *gh.Client, cfg *config.Config, ep compat.Endpoints, base, tip string) *dataFile {
	d := &dataFile{path: cfg.Compatibility.File}
	var mainErr error
	d.main, d.onMain, mainErr = c.FileAt(ctx, Repo, tip, d.path)
	branch, onBranch, branchErr := c.FileAt(ctx, Repo, syncBranch, d.path)
	d.unread, d.mainUnread = branchErr != nil, mainErr != nil
	if mainErr != nil {
		// Without main's copy, its format can't be checked, so collecting on the branch's copy
		// could put an older format over a newer Leo's: the data stays as the branch has it.
		d.err = errors.Join(mainErr, branchErr)
		if onBranch {
			d.next, d.changes = branch, []string{unlisted}
		}
		return d
	}
	// A copy on main in a format this leo doesn't read, a newer leo's, stays as it is whatever Leo's
	// branch has: collecting on the branch's copy would put an older format over it.
	var format *compat.FormatError
	if _, err := compat.Parse(d.main); errors.As(err, &format) {
		d.err = fmt.Errorf("%s on %s: %w", d.path, base, err)
		return d
	}
	prev, from := d.main, base
	switch {
	case branchErr != nil:
		// The branch's copy has what the sources showed Leo's last run, and collecting on main's
		// reads that again.
		c.Logf("%s: collecting on %s's copy, since I can't read %s's: %v", Repo, base, syncBranch, branchErr)
	case onBranch:
		prev, from = branch, syncBranch
	}
	next, err := d.collect(ctx, c, compat.New(c, cfg, ep), prev, from)
	if err != nil {
		d.err, next = err, prev
	}
	if !bytes.Equal(next, d.main) {
		d.next, d.changes = next, describe(d.main, next)
	}
	return d
}

// collectAgainAfter is how long a collection that failed waits before it's tried once more.
var collectAgainAfter = 10 * time.Second

// collect returns the data collected again on top of prev, the copy on from. A copy that Leo
// can't read, such as one in a newer Leo's format, fails at once. A collection that fails is tried
// once more, after collectAgainAfter: most faults pass, and GitHub's aren't retried before.
func (d *dataFile) collect(ctx context.Context, c *gh.Client, collector *compat.Collector, prev []byte, from string) ([]byte, error) {
	data, err := compat.Parse(prev)
	if err != nil {
		return nil, fmt.Errorf("%s on %s: %w", d.path, from, err)
	}
	collected, err := collector.Collect(ctx, data)
	if err != nil && ctx.Err() == nil {
		c.Warnf("%s: collecting the compatibility data failed, so I'll try once more: %v", Repo, err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(collectAgainAfter):
		}
		data, _ = compat.Parse(prev) // as it was: the second try builds on the same copy
		collected, err = collector.Collect(ctx, data)
	}
	if err != nil {
		return nil, err
	}
	return collected.Marshal()
}

// describe lists what next changes in main's copy of the data, a line each.
func describe(main, next []byte) []string {
	was, errWas := compat.Parse(main)
	now, errNow := compat.Parse(next)
	if errWas != nil || errNow != nil {
		return []string{unlisted}
	}
	if changes := compat.Changes(was, now); len(changes) > 0 {
		return changes
	}
	// Changes names no line, so either the copies differ only in how they're written, which
	// writing both as Leo does shows, or in a way that no line names.
	a, errA := was.Marshal()
	b, errB := now.Marshal()
	if errA == nil && errB == nil && bytes.Equal(a, b) {
		return []string{"no release changed, only how the file is written"}
	}
	return []string{"changes that only the diff shows"}
}

// lines describes the data that the pull request carries, a line each, and is empty if it
// carries none.
func (d *dataFile) lines() []string {
	if d == nil {
		return nil
	}
	return d.changes
}

// pinned lists the repos that leo.yaml gives docs pins, in order.
func pinned(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	var repos []string
	for _, name := range slices.Sorted(maps.Keys(cfg.Repos)) {
		if len(cfg.Repos[name].Docs) > 0 {
			repos = append(repos, name)
		}
	}
	return repos
}

// apply moves every pin of a released SDK that names an older version to its latest, and returns
// the files that changed, by path, the SDKs it bumped, and the pins it couldn't find.
func apply(cfg *config.Config, repos []string, latest map[string]gh.Release, files map[string][]byte) (map[string][]byte, []Bump, []string) {
	next := map[string][]byte{}
	var bumps []Bump
	var missing []string
	for _, repo := range repos {
		rel, released := latest[repo]
		bump := Bump{Repo: repo, Release: rel, Version: strings.TrimPrefix(rel.Tag, "v")}
		for _, p := range cfg.Repo(repo).Docs {
			content, ok := next[p.File]
			if !ok {
				content, ok = files[p.File]
			}
			if !ok {
				missing = append(missing, fmt.Sprintf("%s: `%s` is gone", repo, p.File))
				continue
			}
			re := pinRE(p.Pin)
			matches := re.FindAllSubmatchIndex(content, -1)
			if len(matches) == 0 {
				missing = append(missing, fmt.Sprintf("%s: `%s` doesn't have %s", repo, p.File, inline(p.Pin)))
				continue
			}
			if !released {
				continue
			}
			changed := false
			for i := len(matches) - 1; i >= 0; i-- {
				start, end := matches[i][2], matches[i][3]
				old := string(content[start:end])
				if semver.Compare("v"+old, "v"+bump.Version) >= 0 {
					continue
				}
				content = slices.Concat(content[:start], []byte(bump.Version), content[end:])
				changed = true
				if !slices.Contains(bump.From, old) {
					bump.From = append(bump.From, old)
				}
			}
			if changed {
				next[p.File] = content
				if !slices.Contains(bump.Files, p.File) {
					bump.Files = append(bump.Files, p.File)
				}
			}
		}
		if len(bump.Files) > 0 {
			slices.SortFunc(bump.From, func(a, b string) int { return semver.Compare("v"+a, "v"+b) })
			bumps = append(bumps, bump)
		}
	}
	return next, bumps, missing
}

func pinRE(pin string) *regexp.Regexp {
	before, after, _ := strings.Cut(pin, config.Placeholder)
	return regexp.MustCompile(regexp.QuoteMeta(before) + versionRE + regexp.QuoteMeta(after))
}

// publish pushes next, the files the docs' main needs changed, to Leo's branch and opens or
// updates its pull request, or closes that pull request when main needs nothing. data is nil when
// Leo doesn't collect the compatibility data.
func publish(ctx context.Context, c *gh.Client, base, tip string, files, next map[string][]byte, bumps []Bump, data *dataFile) error {
	b := syncpr.Branch{Repo: Repo, Name: syncBranch, Base: base, Labels: []gh.Label{gh.LabelDocs}}
	pr, err := c.OpenPR(ctx, Repo, syncBranch)
	if err != nil {
		return err
	}
	if pr == nil && data != nil && data.mainUnread && data.next != nil {
		// Nothing shows what the branch's copy changes in main's, which the pull request that
		// carried it may have brought it to when it was merged: only an open one keeps carrying it.
		c.Logf("%s: I can't read %s's copy of the data, so I've left %s's out of a new pull request", Repo, base, syncBranch)
		delete(next, data.path)
		data.next, data.changes = nil, nil
		if len(next) == 0 {
			return nil
		}
	}
	if len(next) == 0 {
		if data == nil {
			c.Logf("%s: %s names every SDK's latest release", Repo, base)
			return b.Settle(ctx, c, pr, fmt.Sprintf("%s names these versions now, so I'm closing this.", base))
		}
		if data.unread && data.err != nil {
			// Neither read nor collected again, the data on the branch may not be on main yet.
			c.Logf("%s: I've left %s as it is, since I can't tell which data it has", Repo, syncBranch)
			return nil
		}
		c.Logf("%s: %s needs no changes", Repo, base)
		return b.Settle(ctx, c, pr, fmt.Sprintf("%s has these changes now, so I'm closing this.", base))
	}
	these := "these versions"
	if data != nil {
		these = "these changes"
	}

	branchTip, err := c.Branch(ctx, Repo, syncBranch)
	if err != nil {
		return err
	}
	if branchTip != "" {
		same, err := branchHas(ctx, c, branchTip, files, next)
		if err != nil {
			return err
		}
		if same {
			shown, err := b.Shown(ctx, c, pr, branchTip)
			if err != nil {
				return err
			}
			if shown {
				c.Logf("%s: %s already has %s", Repo, syncBranch, these)
				return nil
			}
		}
		others, err := c.CommitsByOthers(ctx, Repo, base, syncBranch)
		if err != nil {
			return err
		}
		if others {
			return b.LeaveAlone(ctx, c, pr, gh.MarkerDocsLocked, digest(next), lockedComment(bumps, data))
		}
	}

	var changes []gh.Change
	for _, path := range slices.Sorted(maps.Keys(next)) {
		changes = append(changes, gh.Change{Path: path, Mode: "100644", Content: next[path]})
	}
	return b.Publish(ctx, c, syncpr.Update{
		Parent: tip, Changes: changes, Message: commitMessage(bumps, data),
		Title: title(bumps), Body: prBody(bumps, data), Tip: branchTip, PR: pr,
	})
}

// branchHas reports whether the branch at tip has each file that main has or next changes, as
// next has it, or else as main has it.
func branchHas(ctx context.Context, c *gh.Client, tip string, files, next map[string][]byte) (bool, error) {
	paths := slices.Concat(slices.Collect(maps.Keys(files)), slices.Collect(maps.Keys(next)))
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		want, ok := next[path]
		if !ok {
			want = files[path]
		}
		got, ok, err := c.FileAt(ctx, Repo, tip, path)
		if err != nil || !ok || string(got) != string(want) {
			return false, err
		}
	}
	return true, nil
}

// digest names the files next changes and their contents, for the comment Leo leaves once per
// set of changes.
func digest(next map[string][]byte) string {
	h := sha256.New()
	for _, path := range slices.Sorted(maps.Keys(next)) {
		fmt.Fprintf(h, "%s\x00%d\x00", path, len(next[path]))
		h.Write(next[path])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// report opens or updates the failure issue, keyed by what's missing, so that a person's close
// holds until another pin goes missing.
func report(ctx context.Context, c *gh.Client, tip string, missing []string, runURL string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "I couldn't find every version pin that leo.yaml lists in the docs at %s, so I can't keep these current:\n\n", docsCommit(tip))
	for _, m := range missing {
		fmt.Fprintf(&b, "- %s\n", m)
	}
	b.WriteString("\nFix the pin in leo.yaml, or put the text back in the docs.")
	key := sha256.Sum256([]byte(strings.Join(missing, "\n")))
	return failures.Report(ctx, c, hex.EncodeToString(key[:8]), b.String(), runURL, "")
}

// reportData opens or updates the issue about a collection that failed, keyed by its error, so
// that a person's close holds until a collection fails another way.
func reportData(ctx context.Context, c *gh.Client, err error, runURL string) error {
	text := gh.Unmarked(err.Error())
	fence := gh.CodeFence(text)
	summary := fmt.Sprintf("I couldn't collect the SDK compatibility data for the docs:\n\n%s\n%s\n%s\n\n"+
		"The version bumps still go out, with the data the pull request had. If I can't read that data, "+
		"or can't read main's while no pull request is open, they go out without it, "+
		"and the next run that collects reads it again from the sources.", fence, text, fence)
	key := sha256.Sum256([]byte(err.Error()))
	return compatFailures.Report(ctx, c, hex.EncodeToString(key[:8]), summary, runURL, "")
}

// title is the pull request's: a bump's, if it has any, else the data's.
func title(bumps []Bump) string {
	if len(bumps) > 0 {
		return prTitle
	}
	return dataTitle
}

func prBody(bumps []Bump, data *dataFile) string {
	var b strings.Builder
	if len(bumps) > 0 {
		b.WriteString("Moves the versions in the docs' install snippets and examples to each SDK's latest release.\n\n")
		for _, bump := range bumps {
			files := make([]string, len(bump.Files))
			for i, f := range bump.Files {
				files[i] = "`" + f + "`"
			}
			fmt.Fprintf(&b, "- %s [%s](%s), from %s: %s\n", bump.Repo, bump.Version, bump.Release.URL, strings.Join(bump.From, ", "), strings.Join(files, ", "))
		}
		b.WriteString("\n")
	}
	if lines := data.lines(); len(lines) > 0 {
		fmt.Fprintf(&b, "Updates `%s`, which the compatibility page reads:\n\n", data.path)
		for _, line := range lines {
			fmt.Fprintf(&b, "- %s\n", line)
		}
		b.WriteString("\n")
	}
	if len(bumps) > 0 {
		b.WriteString("The changelog and upgrade notes on each SDK's page are still yours to write. ")
	}
	b.WriteString("I'll update this branch as new releases come out.")
	return b.String()
}

func commitMessage(bumps []Bump, data *dataFile) string {
	var b strings.Builder
	b.WriteString(title(bumps) + "\n\n")
	if len(bumps) > 0 {
		fmt.Fprintf(&b, "To %s.\n", bumpNames(bumps))
	}
	if lines := data.lines(); len(lines) > 0 {
		if len(bumps) > 0 {
			b.WriteString("\n")
		}
		b.WriteString(strings.Join(lines, "\n") + "\n")
	}
	return b.String()
}

func lockedComment(bumps []Bump, data *dataFile) string {
	lines := data.lines()
	var need []string
	if len(bumps) > 0 {
		need = append(need, bumpNames(bumps))
	}
	if len(lines) > 0 {
		need = append(need, "these changes to `"+data.path+"`")
	}
	text := fmt.Sprintf("The docs now need %s, but this branch has commits from someone else, so I've left it alone. ", strings.Join(need, ", and "))
	if len(lines) == 0 {
		return text + "Bump them here, or close this and delete the branch, and I'll open a fresh one."
	}
	// Nobody writes the data by hand, so only a fresh branch can carry it.
	return text + "Close this and delete the branch, and I'll open a fresh one.\n\n- " + strings.Join(lines, "\n- ")
}

func bumpNames(bumps []Bump) string {
	names := make([]string, len(bumps))
	for i, bump := range bumps {
		names[i] = bump.Repo + " " + bump.Version
	}
	return strings.Join(names, ", ")
}

// inline puts text in a code span that its own backticks can't close.
func inline(text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		return fence + " " + text + " " + fence
	}
	return fence + text + fence
}

func docsCommit(sha string) string {
	return fmt.Sprintf("[commit %s](https://github.com/%s/%s/commit/%s)", gh.Short(sha), gh.Org, Repo, sha)
}
