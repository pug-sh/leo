package compat

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/protos"
)

// sdkTopic marks an SDK repo.
const sdkTopic = "pug-sdk"

// sdks returns the releases of every SDK repo: each release tag, and each version its registry
// serves. A release in prev isn't read again, except that a version published before its tag is
// read again once the tag is there, whether it's published is asked again while it isn't, its
// first server is looked for again once a server ships, if it waits for one or that server comes
// before it, and whether it's retracted is read again from the newest tag's go.mod.
func (c *Collector) sdks(ctx context.Context, prev map[string][]Release, servers []Server) (map[string][]Release, error) {
	repos, err := c.gh.Repos(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]Release{}
	for _, repo := range repos {
		if !repo.HasTopic(sdkTopic) {
			continue
		}
		releases, err := c.sdk(ctx, repo.Name, prev[repo.Name], servers)
		if err != nil {
			return nil, err
		}
		if len(releases) > 0 {
			out[repo.Name] = releases
		}
	}
	return out, nil
}

func (c *Collector) sdk(ctx context.Context, repo string, prev []Release, servers []Server) ([]Release, error) {
	tags, err := c.gh.Tags(ctx, repo)
	if err != nil {
		return nil, err
	}
	tagged := map[string]gh.Tag{}
	for _, tag := range tags {
		if version, ok := releaseVersion(tag.Name); ok {
			if _, seen := tagged[version]; !seen {
				tagged[version] = tag
			}
		}
	}
	known := map[string]Release{}
	for _, r := range prev {
		known[r.Version] = r
	}

	registry := c.cfg.Repo(repo).Registry
	published := map[string]Published{}
	switch {
	case registry == "" && len(tagged) > 0:
		return nil, fmt.Errorf("%s: leo.yaml doesn't say where its releases are published: give it a registry", repo)
	case registry == "" || registry == "tags":
		// The tag is the release.
		for version, tag := range tagged {
			published[version] = Published{Version: version, Time: tag.Time}
		}
	default:
		timed := map[string]bool{}
		for version := range tagged {
			timed[version] = true
		}
		for version := range known {
			timed[version] = true
		}
		list, err := c.src.published(ctx, registry, timed)
		if err != nil {
			return nil, err
		}
		// A registry lists none for a package it doesn't have. Once the data has one published
		// there, either leo.yaml names the wrong package, which would read every new release as
		// unpublished without a word, or every release was taken off the registry. Leo can't tell
		// which, so both fail, the second until a release is published there again.
		if i := slices.IndexFunc(prev, func(r Release) bool { return r.Published }); len(list) == 0 && i >= 0 {
			return nil, fmt.Errorf("%s: registry %s lists no release, though %s was published there: check the registry in leo.yaml, "+
				"and if it's right, every release was taken off it, and this lasts until one is published again", repo, registry, prev[i].Version)
		}
		for _, p := range list {
			published[p.Version] = p
		}
	}

	versions := slices.Concat(slices.Collect(maps.Keys(known)), slices.Collect(maps.Keys(tagged)), slices.Collect(maps.Keys(published)))
	slices.SortFunc(versions, compareVersions)
	versions = slices.Compact(versions)
	out := make([]Release, 0, len(versions))
	for _, version := range versions {
		r, ok := known[version]
		_, isTagged := tagged[version]
		switch {
		case !ok:
			if r, err = c.release(ctx, repo, version, tagged, published, servers); err != nil {
				return nil, err
			}
		case !r.Tagged && isTagged:
			// Published before it was tagged: the tag is read now, and what the data knows of the
			// version's publication and retraction stays.
			was := r
			if r, err = c.release(ctx, repo, version, tagged, published, servers); err != nil {
				return nil, err
			}
			r.Published, r.Retracted = was.Published, was.Retracted
		case r.BuiltFrom != nil && c.stale(r.BuiltFrom):
			if r.BuiltFrom, err = c.builtFrom(ctx, r.BuiltFrom.ProtoCommit, servers); err != nil {
				return nil, err
			}
		}
		if !r.Published {
			_, r.Published = published[version]
		}
		out = append(out, r)
	}

	if len(tagged) > 0 {
		newest := slices.MaxFunc(slices.Collect(maps.Values(tagged)), func(a, b gh.Tag) int {
			va, _ := releaseVersion(a.Name)
			vb, _ := releaseVersion(b.Name)
			return compareVersions(va, vb)
		})
		retractions, ok, err := c.retractions(ctx, repo, newest.Name)
		if err != nil {
			return nil, err
		}
		if ok {
			for i := range out {
				out[i].Retracted = retracted(out[i].Version, retractions)
			}
		}
	}
	return out, nil
}

// stale reports whether b's first server may be wrong now: a server has shipped since, and b
// waits for one, or the server that shipped comes before b's in version order. A server becomes
// a first server only by shipping, or by its tag coming back after it was gone when b was found,
// which is rare enough that b then waits for the next server to ship to be looked at again.
func (c *Collector) stale(b *BuiltFrom) bool {
	return c.shippedSince != "" && (b.FirstServer == "" || compareVersions(c.shippedSince, b.FirstServer) < 0)
}

// release reads a version leo hasn't seen before, or one it saw published whose tag has come
// since. A tagged release without protocol.json gets built_from, from the proto commit its
// Makefile pins.
func (c *Collector) release(ctx context.Context, repo, version string, tagged map[string]gh.Tag, published map[string]Published, servers []Server) (Release, error) {
	r := Release{Version: version, Time: published[version].Time}
	tag, ok := tagged[version]
	if !ok {
		return r, nil
	}
	r.Tagged, r.Time = true, tag.Time
	var err error
	if r.Protocol, err = c.protocol(ctx, repo, tag.Name); err != nil {
		return Release{}, err
	}
	if r.Protocol != nil {
		return r, nil
	}
	commit, err := c.protoCommit(ctx, repo, tag.Name)
	if err != nil {
		return Release{}, err
	}
	if r.BuiltFrom, err = c.builtFrom(ctx, commit, servers); err != nil {
		return Release{}, err
	}
	return r, nil
}

// protoCommit returns the Buf commit of pug's protos that the Makefile at tag pins. Only the
// commit matters here, so a Makefile missing what proto syncs need besides it is fine.
func (c *Collector) protoCommit(ctx context.Context, repo, tag string) (string, error) {
	data, ok, err := c.gh.FileAt(ctx, repo, tag, "Makefile")
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%s: %s has neither %s nor a Makefile", repo, tag, protocolFile)
	}
	mk, _ := protos.ParseMakefile(data)
	if mk.Commit == "" {
		return "", fmt.Errorf("%s: the Makefile at %s has no PROTO_COMMIT", repo, tag)
	}
	return mk.Commit, nil
}

// retractions returns the versions the go.mod at tag retracts, and false if there's no go.mod.
func (c *Collector) retractions(ctx context.Context, repo, tag string) ([]modfile.VersionInterval, bool, error) {
	data, ok, err := c.gh.FileAt(ctx, repo, tag, "go.mod")
	if err != nil || !ok {
		return nil, false, err
	}
	f, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil {
		return nil, false, fmt.Errorf("%s: go.mod at %s: %w", repo, tag, err)
	}
	intervals := make([]modfile.VersionInterval, len(f.Retract))
	for i, r := range f.Retract {
		intervals[i] = r.VersionInterval
	}
	return intervals, true, nil
}

func retracted(version string, retractions []modfile.VersionInterval) bool {
	v := "v" + version
	for _, r := range retractions {
		if semver.Compare(v, r.Low) >= 0 && semver.Compare(v, r.High) <= 0 {
			return true
		}
	}
	return false
}
