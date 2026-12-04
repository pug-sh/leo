// Package docs keeps the SDK versions that pug-sh/docs names, in its install snippets and
// examples, at each SDK's latest release, through one pull request.
package docs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/release"
	"github.com/pug-sh/leo/internal/syncpr"
)

const (
	Repo       = "docs"
	syncBranch = "leo/sdk-versions"

	prTitle = "Bump SDK versions in the docs"
)

// The failure issue goes in Leo's own repo, which is public and on Inbox, since the fix is most
// often in leo.yaml.
var failures = syncpr.Failures{Repo: "leo", Title: "Docs version bump failed", Marker: gh.MarkerDocsFailed}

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

// Run opens or updates the pull request that bumps the docs to each SDK's latest release, closes
// it once the docs' main has them, and reports pins that the docs no longer have.
func Run(ctx context.Context, c *gh.Client, cfg *config.Config, runURL string) error {
	repos := pinned(cfg)
	if len(repos) == 0 {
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

	var problems error
	if len(missing) > 0 {
		problems = report(ctx, c, tip, missing, runURL)
	}
	err = publish(ctx, c, base, tip, files, next, bumps)
	if err == nil && len(missing) == 0 {
		err = failures.Close(ctx, c, fmt.Sprintf("The docs at %s have every pin again, so I'm closing this.", docsCommit(tip)))
	}
	return errors.Join(problems, err)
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

// publish pushes next, the files the docs' main needs bumped, to Leo's branch and opens or updates
// its pull request, or closes that pull request when main needs nothing.
func publish(ctx context.Context, c *gh.Client, base, tip string, files, next map[string][]byte, bumps []Bump) error {
	b := syncpr.Branch{Repo: Repo, Name: syncBranch, Base: base}
	pr, err := c.OpenPR(ctx, Repo, syncBranch)
	if err != nil {
		return err
	}
	if len(next) == 0 {
		c.Logf("%s: %s names every SDK's latest release", Repo, base)
		return b.Settle(ctx, c, pr, fmt.Sprintf("%s names these versions now, so I'm closing this.", base))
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
				c.Logf("%s: %s already has these versions", Repo, syncBranch)
				return nil
			}
		}
		others, err := c.CommitsByOthers(ctx, Repo, base, syncBranch)
		if err != nil {
			return err
		}
		if others {
			return b.LeaveAlone(ctx, c, pr, gh.MarkerDocsLocked, digest(next), lockedComment(bumps))
		}
	}

	var changes []gh.Change
	for _, path := range slices.Sorted(maps.Keys(next)) {
		changes = append(changes, gh.Change{Path: path, Mode: "100644", Content: next[path]})
	}
	return b.Publish(ctx, c, syncpr.Update{
		Parent: tip, Changes: changes, Message: commitMessage(bumps),
		Title: prTitle, Body: prBody(bumps), Tip: branchTip, PR: pr,
	})
}

// branchHas reports whether the branch at tip has the files main has, bumped as next has them.
func branchHas(ctx context.Context, c *gh.Client, tip string, files, next map[string][]byte) (bool, error) {
	for _, path := range slices.Sorted(maps.Keys(files)) {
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

// digest names the bumped files, for the comment Leo leaves once per set of them.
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

func prBody(bumps []Bump) string {
	var b strings.Builder
	b.WriteString("Moves the versions in the docs' install snippets and examples to each SDK's latest release.\n\n")
	for _, bump := range bumps {
		files := make([]string, len(bump.Files))
		for i, f := range bump.Files {
			files[i] = "`" + f + "`"
		}
		fmt.Fprintf(&b, "- %s [%s](%s), from %s: %s\n", bump.Repo, bump.Version, bump.Release.URL, strings.Join(bump.From, ", "), strings.Join(files, ", "))
	}
	b.WriteString("\nThe changelog and upgrade notes on each SDK's page are still yours to write. I'll update this branch as new releases come out.")
	return b.String()
}

func commitMessage(bumps []Bump) string {
	names := make([]string, len(bumps))
	for i, bump := range bumps {
		names[i] = bump.Repo + " " + bump.Version
	}
	return fmt.Sprintf("%s\n\nTo %s.\n", prTitle, strings.Join(names, ", "))
}

func lockedComment(bumps []Bump) string {
	names := make([]string, len(bumps))
	for i, bump := range bumps {
		names[i] = bump.Repo + " " + bump.Version
	}
	return fmt.Sprintf("The docs now need %s, but this branch has commits from someone else, so I've left it alone. "+
		"Bump them here, or close this and delete the branch, and I'll open a fresh one.", strings.Join(names, ", "))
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
