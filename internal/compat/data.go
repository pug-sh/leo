// Package compat collects which SDK releases work with which pug server releases, for the
// compatibility page in pug-sh/docs.
package compat

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// Format is the layout of the data file this leo reads and writes.
const Format = 1

// Data is the data file, which leo docs alone writes. Fields are declared in the order of their
// JSON names, format first, so the file's keys come out sorted, except inside a protocol, which
// keeps protocol.json's order.
type Data struct {
	Format int `json:"format"`
	// BeforeProtocol is, by SDK repo, the packages its releases from before protocol.json call, as
	// leo.yaml has them.
	BeforeProtocol map[string][]string `json:"before_protocol"`
	// SDKs is every release of each SDK, by repo.
	SDKs map[string][]Release `json:"sdks"`
	// Servers is every release of pug.
	Servers []Server `json:"servers"`
}

// Server is a release of pug.
type Server struct {
	// Protocol is the tag's protocol.json, or nil if it has none.
	Protocol jsontext.Value `json:"protocol"`
	// Shipped is whether the release's server image exists.
	Shipped bool `json:"shipped"`
	// Tested is "<repo>/<version>" for each SDK capture the tag replays, or nil if the tag has no
	// capture directory.
	Tested  []string  `json:"tested"`
	Time    time.Time `json:"time"`
	Version string    `json:"version"`
	// tag is the release's tag as this run listed it, with or without its v, for builtFrom to
	// compare with. The file doesn't keep it, and it's "" while the tag is gone.
	tag string
}

// Release is a release of an SDK: a tag, a published version, or both. Once Tagged or Published
// is true, it stays so: a tag that's deleted, or a version a registry stops listing, was a release.
type Release struct {
	// BuiltFrom is set only for a tagged release without protocol.json.
	BuiltFrom *BuiltFrom     `json:"built_from"`
	Protocol  jsontext.Value `json:"protocol"`
	Published bool           `json:"published"`
	Retracted bool           `json:"retracted"`
	Tagged    bool           `json:"tagged"`
	// Time is the tag's time, or the publish time of a version with no tag.
	Time    time.Time `json:"time"`
	Version string    `json:"version"`
}

// BuiltFrom is where a release's protos came from, for a release from before protocol.json.
type BuiltFrom struct {
	// FirstServer is the first shipped server, in version order, with the protos: by How, the
	// first whose tag contains PugCommit, or the first tagged at or after the proto commit was
	// pushed. It's "" while none is.
	FirstServer string `json:"first_server,omitempty"`
	// How is "source" when Buf names the pug commit the protos were pushed from, and "time" when
	// it names none, so the first server is found by the proto commit's time instead.
	How         string `json:"how"`
	ProtoCommit string `json:"proto_commit"`
	// PugCommit is the pug commit the protos were pushed from; "" when How is "time".
	PugCommit string `json:"pug_commit,omitempty"`
}

// FormatError is Parse's error for data in a format this leo doesn't read, such as one that a
// newer leo wrote.
type FormatError struct{ Format int }

func (e *FormatError) Error() string {
	return fmt.Sprintf("compatibility data has format %d, and this leo reads only format %d", e.Format, Format)
}

// Parse reads the data file. No file, nil, gives the empty data a first run starts from.
func Parse(data []byte) (*Data, error) {
	d := Data{Format: Format}
	if len(data) > 0 {
		// The format is read first, alone: another format may give the other keys other shapes.
		var head struct {
			Format int `json:"format"`
		}
		if err := json.Unmarshal(data, &head); err != nil {
			return nil, fmt.Errorf("compatibility data: %w", err)
		}
		if head.Format != Format {
			return nil, &FormatError{Format: head.Format}
		}
		if err := json.Unmarshal(data, &d); err != nil {
			return nil, fmt.Errorf("compatibility data: %w", err)
		}
	}
	if d.BeforeProtocol == nil {
		d.BeforeProtocol = map[string][]string{}
	}
	if d.SDKs == nil {
		d.SDKs = map[string][]Release{}
	}
	// A null protocol decodes as the bytes null; nil is what the rest of leo reads as none.
	for i := range d.Servers {
		d.Servers[i].Protocol = nilIfNull(d.Servers[i].Protocol)
	}
	for _, releases := range d.SDKs {
		for i := range releases {
			releases[i].Protocol = nilIfNull(releases[i].Protocol)
		}
	}
	return &d, nil
}

func nilIfNull(raw jsontext.Value) jsontext.Value {
	if string(raw) == "null" {
		return nil
	}
	return raw
}

// Marshal encodes d as the file holds it: servers, releases and captures in version order,
// packages sorted, times in UTC to the second, a 2-space indent and no HTML escaping. A run that
// finds nothing new so writes the same bytes. d itself is left as it is.
func (d *Data) Marshal() ([]byte, error) {
	out := Data{
		Format:         d.Format,
		BeforeProtocol: make(map[string][]string, len(d.BeforeProtocol)),
		SDKs:           make(map[string][]Release, len(d.SDKs)),
		Servers:        make([]Server, len(d.Servers)),
	}
	for repo, packages := range d.BeforeProtocol {
		packages = slices.Clone(packages)
		slices.Sort(packages)
		out.BeforeProtocol[repo] = packages
	}
	for i, s := range d.Servers {
		s.Time = toSecond(s.Time)
		s.Tested = slices.Clone(s.Tested)
		slices.SortFunc(s.Tested, compareCaptures)
		out.Servers[i] = s
	}
	slices.SortFunc(out.Servers, func(a, b Server) int { return compareVersions(a.Version, b.Version) })
	for repo, releases := range d.SDKs {
		sorted := make([]Release, len(releases))
		for i, r := range releases {
			r.Time = toSecond(r.Time)
			sorted[i] = r
		}
		slices.SortFunc(sorted, func(a, b Release) int { return compareVersions(a.Version, b.Version) })
		out.SDKs[repo] = sorted
	}

	// Deterministic sorts the maps by key. FormatNilSliceAsNull writes a missing capture list as
	// null rather than []. PreserveRawStrings keeps the escapes protocol.json was written with.
	// HTML isn't escaped, since v2 does that only when asked.
	data, err := json.Marshal(out,
		json.Deterministic(true),
		json.FormatNilSliceAsNull(true),
		jsontext.PreserveRawStrings(true),
		jsontext.WithIndent("  "),
	)
	if err != nil {
		return nil, fmt.Errorf("compatibility data: %w", err)
	}
	return append(data, '\n'), nil
}

func toSecond(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

// compareCaptures orders "<repo>/<version>" captures by repo, then by version.
func compareCaptures(a, b string) int {
	repoA, versionA, _ := strings.Cut(a, "/")
	repoB, versionB, _ := strings.Cut(b, "/")
	return cmp.Or(strings.Compare(repoA, repoB), compareVersions(versionA, versionB), strings.Compare(a, b))
}

var releaseTag = regexp.MustCompile(`^v?(\d+\.\d+\.\d+)$`)

// releaseVersion returns the version a release tag or a published version names, without its v.
// Anything else is not a release: a prerelease, though release.Version takes one, or a number
// with a leading zero, which release.Version rejects too.
func releaseVersion(tag string) (string, bool) {
	m := releaseTag.FindStringSubmatch(tag)
	if m == nil || !semver.IsValid("v"+m[1]) {
		return "", false
	}
	return m[1], true
}

// compareVersions orders two versions without their v by number: 0.0.9 before 0.0.10.
func compareVersions(a, b string) int {
	return semver.Compare("v"+a, "v"+b)
}
