package compat

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Changes lists what next adds to base, or changes in it, a line each, for the pull request
// that carries next. Releases match by version. pug comes first: its new releases, then those
// that shipped since. Then the SDKs: new releases oldest first, then what changed in known ones,
// by repo and version, then repos that left and before_protocol edits. A first collection, with
// nothing in base, is one line.
func Changes(base, next *Data) []string {
	if len(base.Servers) == 0 && countReleases(base.SDKs) == 0 {
		return []string{fmt.Sprintf("every pug tag (%d) and SDK version (%d), collected for the first time", len(next.Servers), countReleases(next.SDKs))}
	}
	var lines []string

	oldServers := map[string]Server{}
	for _, s := range base.Servers {
		oldServers[s.Version] = s
	}
	var shipped []string
	for _, s := range sortedServers(next.Servers) {
		old, known := oldServers[s.Version]
		switch {
		case !known && s.Shipped:
			lines = append(lines, "pug v"+s.Version)
		case !known:
			lines = append(lines, "pug v"+s.Version+" (no image yet)")
		case s.Shipped && !old.Shipped:
			shipped = append(shipped, "pug v"+s.Version+" shipped its images")
		}
	}
	lines = append(lines, shipped...)

	type added struct {
		repo string
		Release
	}
	var news []added
	var changed []string
	for _, repo := range slices.Sorted(maps.Keys(next.SDKs)) {
		oldReleases := map[string]Release{}
		for _, r := range base.SDKs[repo] {
			oldReleases[r.Version] = r
		}
		for _, r := range sortedReleases(next.SDKs[repo]) {
			old, known := oldReleases[r.Version]
			if !known {
				news = append(news, added{repo, r})
				continue
			}
			name := repo + " " + r.Version
			if r.Tagged && !old.Tagged {
				changed = append(changed, name+" got its tag")
			}
			if r.Published && !old.Published {
				changed = append(changed, name+" reached its registry")
			}
			switch {
			case r.Retracted && !old.Retracted:
				changed = append(changed, name+" retracted")
			case !r.Retracted && old.Retracted:
				changed = append(changed, name+" no longer retracted")
			}
			switch first, was := firstServer(r), firstServer(old); {
			case first == was:
			case was == "":
				changed = append(changed, name+" now needs v"+first)
			case first == "":
				changed = append(changed, name+" now waits for a server with its protos, instead of v"+was)
			default:
				changed = append(changed, name+" now needs v"+first+", instead of v"+was)
			}
		}
	}
	slices.SortStableFunc(news, func(a, b added) int {
		return cmp.Or(a.Time.Compare(b.Time), strings.Compare(a.repo, b.repo), compareVersions(a.Version, b.Version))
	})
	for _, r := range news {
		line := r.repo + " " + r.Version
		if !r.Published {
			line += " (not published yet)"
		}
		lines = append(lines, line)
	}
	lines = append(lines, changed...)

	for _, repo := range slices.Sorted(maps.Keys(base.SDKs)) {
		if _, ok := next.SDKs[repo]; !ok && len(base.SDKs[repo]) > 0 {
			lines = append(lines, repo+": no longer a public pug-sdk repo, so its releases are gone")
		}
	}
	repos := slices.Concat(slices.Collect(maps.Keys(base.BeforeProtocol)), slices.Collect(maps.Keys(next.BeforeProtocol)))
	slices.Sort(repos)
	for _, repo := range slices.Compact(repos) {
		was, now := sortedNames(base.BeforeProtocol[repo]), sortedNames(next.BeforeProtocol[repo])
		if !slices.Equal(was, now) {
			list := strings.Join(now, ", ")
			if list == "" {
				list = "none"
			}
			lines = append(lines, repo+" before_protocol: "+list)
		}
	}
	return lines
}

func countReleases(sdks map[string][]Release) int {
	n := 0
	for _, releases := range sdks {
		n += len(releases)
	}
	return n
}

func firstServer(r Release) string {
	if r.BuiltFrom == nil {
		return ""
	}
	return r.BuiltFrom.FirstServer
}

func sortedServers(servers []Server) []Server {
	return slices.SortedFunc(slices.Values(servers), func(a, b Server) int { return compareVersions(a.Version, b.Version) })
}

func sortedReleases(releases []Release) []Release {
	return slices.SortedFunc(slices.Values(releases), func(a, b Release) int { return compareVersions(a.Version, b.Version) })
}

func sortedNames(names []string) []string {
	return slices.Sorted(slices.Values(names))
}
