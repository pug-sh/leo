package compat

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/pug-sh/leo/internal/gh"
)

const (
	// capturesDir holds, at a pug tag, the SDK captures its release check replays: one directory
	// per capture, <repo>/<version>.
	capturesDir = "testdata/sdk-captures"
	// bundlesFile, in a capture, names the SDK releases it bundles, by repo, whose captures it
	// replays instead of its own.
	bundlesFile = "bundles.json"
)

// captureRepo is the name of an SDK repo. Anything else under capturesDir isn't a capture.
var captureRepo = regexp.MustCompile(`^sdk-[a-z0-9-]+$`)

// servers returns prev with the releases pug tagged since, in version order. A release in prev
// is never read again, except whether its image exists while it doesn't: a tag's protocol.json
// and captures don't change.
func (c *Collector) servers(ctx context.Context, prev []Server) ([]Server, error) {
	tags, err := c.gh.Tags(ctx, ServerRepo)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(prev)
	known := make(map[string]int, len(out))
	for i, s := range out {
		known[s.Version] = i
	}
	for _, tag := range tags {
		version, ok := releaseVersion(tag.Name)
		if !ok {
			continue
		}
		if i, ok := known[version]; ok {
			if out[i].tag == "" {
				out[i].tag = tag.Name
			}
			if !out[i].Shipped {
				if out[i].Shipped, err = c.src.imageExists(ctx, version); err != nil {
					return nil, err
				}
			}
			continue
		}
		s, err := c.server(ctx, tag, version)
		if err != nil {
			return nil, err
		}
		known[version] = len(out)
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Server) int { return compareVersions(a.Version, b.Version) })
	return out, nil
}

// server reads a release pug tagged.
func (c *Collector) server(ctx context.Context, tag gh.Tag, version string) (Server, error) {
	s := Server{Version: version, Time: tag.Time, tag: tag.Name}
	var err error
	if s.Protocol, err = c.protocol(ctx, ServerRepo, tag.Name); err != nil {
		return Server{}, err
	}
	if s.Tested, err = c.captures(ctx, tag.Name); err != nil {
		return Server{}, err
	}
	if s.Shipped, err = c.src.imageExists(ctx, version); err != nil {
		return Server{}, err
	}
	return s, nil
}

// captures lists the SDK captures pug has at tag, as <repo>/<version>, or nil if it has no
// capture directory. A capture with a bundles.json counts only when every capture it names is
// there too, which one of a prerelease never is, and a bundles.json that names none, or something
// that isn't an SDK repo and its version, fails.
func (c *Collector) captures(ctx context.Context, tag string) ([]string, error) {
	sha, err := c.gh.DirSHA(ctx, ServerRepo, tag, capturesDir)
	if err != nil || sha == "" {
		return nil, err
	}
	entries, err := c.gh.Tree(ctx, ServerRepo, sha)
	if err != nil {
		return nil, err
	}
	var found []string
	byDir := map[string]string{} // a capture's directory, as the tree names it, to the capture
	for _, e := range entries {
		repo, dir, ok := strings.Cut(e.Path, "/")
		if e.Type != "tree" || !ok || strings.Contains(dir, "/") || !captureRepo.MatchString(repo) {
			continue
		}
		version, ok := releaseVersion(dir)
		if !ok {
			continue
		}
		capture := repo + "/" + version
		if !slices.Contains(found, capture) {
			found = append(found, capture)
		}
		byDir[e.Path] = capture
	}
	bundles := map[string]string{} // a capture to its bundles.json blob
	for _, e := range entries {
		dir, file := path.Split(e.Path)
		if capture, ok := byDir[strings.TrimSuffix(dir, "/")]; ok && e.Type == "blob" && file == bundlesFile {
			bundles[capture] = e.SHA
		}
	}

	tested := []string{}
	for _, capture := range found {
		if sha, ok := bundles[capture]; ok {
			complete, err := c.bundled(ctx, tag, capture, sha, found)
			if err != nil {
				return nil, err
			}
			if !complete {
				continue
			}
		}
		tested = append(tested, capture)
	}
	slices.SortFunc(tested, compareCaptures)
	return tested, nil
}

// bundled reports whether every capture a bundles.json names is among found, which one of a
// prerelease never is, since the data has releases only. A bundles.json that names no capture, or
// something that isn't an SDK repo and its version, is broken, and an error.
func (c *Collector) bundled(ctx context.Context, tag, capture, sha string, found []string) (bool, error) {
	data, err := c.gh.Blob(ctx, ServerRepo, sha)
	if err != nil {
		return false, err
	}
	file := fmt.Sprintf("%s: %s/%s/%s at %s", ServerRepo, capturesDir, capture, bundlesFile, tag)
	var named map[string]string
	if err := json.Unmarshal(data, &named); err != nil {
		return false, fmt.Errorf("%s: %w", file, err)
	}
	if len(named) == 0 {
		return false, fmt.Errorf("%s: it names no capture", file)
	}
	complete := true
	for _, repo := range slices.Sorted(maps.Keys(named)) {
		pre := semver.Prerelease("v" + strings.TrimPrefix(named[repo], "v"))
		version, ok := releaseVersion(strings.TrimSuffix(named[repo], pre))
		if !ok || !captureRepo.MatchString(repo) {
			return false, fmt.Errorf("%s: %q: %q isn't an SDK repo and its version", file, repo, named[repo])
		}
		if pre != "" || !slices.Contains(found, repo+"/"+version) {
			complete = false
		}
	}
	return complete, nil
}
