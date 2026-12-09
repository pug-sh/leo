// Package captures carries the captures that SDK checks keep as workflow artifacts into pug, one
// pull request per release, where pug's SDK compatibility check replays them.
package captures

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/syncpr"
)

const (
	// Repo is where captures go, Base the branch they go into, and Dir where in it.
	Repo = "pug"
	Base = "main"
	Dir  = "testdata/sdk-captures"

	// Label marks a capture's pull request. A pug release stops at pending-captures while one is
	// open, unless it's also labeled capture-deferred.
	Label = "sdk-capture"

	// maxBytes bounds an artifact's zip, and its files the way pug bounds a capture directory:
	// they stay under it.
	maxBytes = 1 << 20

	sdkTopic = "pug-sdk"

	// pointerSDK bundles other SDKs' releases, so what its check keeps is bundles.json, which
	// names them.
	pointerSDK = "sdk-react-native"
)

var failures = syncpr.Failures{Repo: Repo, Title: "SDK capture import failed", Marker: gh.MarkerCapturesFailed}

var (
	// releaseVersion is X.Y.Z without leading zeros, the versions pug's compatibility page lists.
	releaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	// plain is text that reads the same in inline code and can't end it.
	plain = regexp.MustCompile(`^[A-Za-z0-9._/+-]+$`)
)

// SDKRepos lists the SDK repos, by their pug-sdk topic, as Leo's other jobs find them.
func SDKRepos(ctx context.Context, c *gh.Client) ([]string, error) {
	repos, err := c.Repos(ctx)
	if err != nil {
		return nil, err
	}
	var sdks []string
	for _, r := range repos {
		if r.HasTopic(sdkTopic) {
			sdks = append(sdks, r.Name)
		}
	}
	return sdks, nil
}

// Run looks at the SDK repos' capture artifacts and keeps a pull request in pug for each release
// whose capture pug's main doesn't have, carrying the release's newest artifact that passes: one
// that a push of the release's tag or a backfill made in the SDK repo itself, holding the
// release's capture and nothing else. Once that pull request closes, only a newer artifact brings
// the release back. The artifacts it rejects and the API errors go in one issue in pug, which it
// closes once a run rejects nothing and fails nowhere. It returns the API errors.
func Run(ctx context.Context, c *gh.Client, sdkRepos []string, runURL string) error {
	j := &job{c: c, tags: map[string]map[string]string{}}
	j.look(ctx, sdkRepos)
	if len(j.rejected) == 0 && len(j.failed) == 0 {
		return failures.Close(ctx, c, "The last look at the SDK checks' artifacts rejected none and failed nowhere, so I'm closing this.")
	}
	var errs []error
	for _, f := range j.failed {
		errs = append(errs, f.err)
	}
	return errors.Join(errors.Join(errs...), failures.Report(ctx, c, j.key(), j.summary(), runURL, ""))
}

type job struct {
	c *gh.Client
	// main is pug's main when the run started, which every pull request starts from.
	main string
	// tags holds each SDK repo's tags, name to commit, once read.
	tags     map[string]map[string]string
	rejected []rejection
	failed   []failure
}

type rejection struct {
	sdk string
	a   gh.Artifact
	why string
}

type failure struct {
	// where names the repo whose API call failed.
	where string
	err   error
}

func (j *job) look(ctx context.Context, sdkRepos []string) {
	main, err := j.c.Branch(ctx, Repo, Base)
	if err == nil && main == "" {
		err = fmt.Errorf("%s has no branch %s", Repo, Base)
	}
	if err != nil {
		j.fail(Repo, err)
		return
	}
	j.main = main
	for _, sdk := range sdkRepos {
		arts, err := j.c.CaptureArtifacts(ctx, sdk)
		if err != nil {
			j.fail(sdk, err)
			continue
		}
		byName := map[string][]gh.Artifact{}
		for _, a := range arts {
			byName[a.Name] = append(byName[a.Name], a)
		}
		for _, name := range slices.Sorted(maps.Keys(byName)) {
			same := byName[name]
			slices.SortFunc(same, func(a, b gh.Artifact) int { return cmp.Compare(b.ID, a.ID) })
			if err := j.carry(ctx, sdk, name, same); err != nil {
				j.fail(sdk, err)
			}
		}
	}
}

// carry carries the capture of the release that artifacts, all called name, are for: the newest
// that passes, of those newer than what was decided on.
func (j *job) carry(ctx context.Context, sdk, name string, arts []gh.Artifact) error {
	version, ok := strings.CutPrefix(name, gh.CapturePrefix+sdk+"-")
	if !ok {
		j.reject(sdk, arts, fmt.Sprintf("its name doesn't start with `%s%s-`", gh.CapturePrefix, sdk))
		return nil
	}
	if !releaseVersion.MatchString(version) {
		j.reject(sdk, arts, code(version)+" isn't a release version (X.Y.Z)")
		return nil
	}
	r := rel{sdk: sdk, version: version}
	open, upTo, left, err := j.decided(ctx, r)
	if err != nil {
		return err
	}
	// What was decided stays decided: only a newer artifact, such as a backfill after a capture
	// bug, is looked at.
	arts = slices.DeleteFunc(arts, func(a gh.Artifact) bool { return a.ID <= upTo })
	if len(arts) == 0 {
		j.c.Logf("%s", left)
		return nil
	}
	for _, a := range arts {
		tag, why, err := j.origin(ctx, r, a)
		if err != nil {
			return err
		}
		var files map[string][]byte
		if why == "" {
			if files, why, err = j.fetch(ctx, r, a); err != nil {
				return err
			}
		}
		if why != "" {
			j.reject(sdk, []gh.Artifact{a}, why)
			continue
		}
		return j.publish(ctx, r, a, tag, files, open)
	}
	return nil
}

// decided reads what pug has or had of the release. It returns the release's open pull request,
// the newest artifact already decided on, and what to log when no artifact is newer. pug's main
// having the release decides every artifact, as does a pull request that isn't Leo's or doesn't
// say which artifact it carries. Otherwise Leo's pull request, open or the last one closed, decided
// the artifact it carried and older ones: one a person closed refused that capture, and one that
// merged carried it, until the capture left main again, as a retired major's captures do.
func (j *job) decided(ctx context.Context, r rel) (open *gh.PR, upTo int64, left string, err error) {
	dir, err := j.c.DirSHA(ctx, Repo, j.main, r.dir())
	if err != nil {
		return nil, 0, "", err
	}
	if dir != "" {
		return nil, math.MaxInt64, fmt.Sprintf("%s: %s already has %s's capture", Repo, Base, r), nil
	}
	open, err = j.c.OpenPR(ctx, Repo, r.branch())
	if err != nil {
		return nil, 0, "", err
	}
	if open != nil {
		// The label is what holds a server release back, so it goes back on if it's gone.
		if open.Author == gh.BotLogin && !slices.Contains(open.Labels, Label) {
			if err := j.c.AddLabels(ctx, Repo, open.Number, Label); err != nil {
				return nil, 0, "", err
			}
		}
		return open, carried(open), fmt.Sprintf("%s: #%d already carries %s's capture", Repo, open.Number, r), nil
	}
	closed, merged, err := j.c.LastClosedPR(ctx, Repo, r.branch())
	if err != nil || closed == nil {
		return nil, 0, "", err
	}
	if merged {
		return nil, carried(closed), fmt.Sprintf("%s: #%d carried %s's capture, and %s no longer has it, so I've left it out", Repo, closed.Number, r, Base), nil
	}
	return nil, carried(closed), fmt.Sprintf("%s: someone closed #%d, %s's capture, so I've left it out", Repo, closed.Number, r), nil
}

// carried is the artifact a pull request's body says it carries, or math.MaxInt64, every
// artifact, for a pull request that isn't Leo's or whose body doesn't say.
func carried(pr *gh.PR) int64 {
	if pr.Author != gh.BotLogin {
		return math.MaxInt64
	}
	args, _ := gh.ParseMarker(pr.Body, gh.MarkerCapture)
	if len(args) != 1 {
		return math.MaxInt64
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id <= 0 {
		return math.MaxInt64
	}
	return id
}

// origin checks that the SDK repo's own release run made the artifact: a push of the release's
// tag at the tag's commit, or a backfill, which someone with write access starts by hand, on any
// branch, for a release that has a tag. It returns the tag, or why the artifact is rejected.
func (j *job) origin(ctx context.Context, r rel, a gh.Artifact) (tag, why string, err error) {
	if a.FromFork {
		return "", "it came from a fork's run", nil
	}
	switch a.Event {
	case "push":
		if a.HeadBranch != "v"+r.version && a.HeadBranch != r.version {
			return "", fmt.Sprintf("its run was a push of %s, not of a %s release tag", code(a.HeadBranch), r.version), nil
		}
		tags, err := j.tagsOf(ctx, r.sdk)
		if err != nil {
			return "", "", err
		}
		commit, ok := tags[a.HeadBranch]
		if !ok {
			return "", fmt.Sprintf("its run was a push of %s, which isn't a tag in %s", code(a.HeadBranch), r.sdk), nil
		}
		if commit != a.HeadSHA {
			return "", fmt.Sprintf("its run was at %s, but tag %s is at %s", gh.Short(a.HeadSHA), code(a.HeadBranch), gh.Short(commit)), nil
		}
		return a.HeadBranch, "", nil
	case "workflow_dispatch":
		tags, err := j.tagsOf(ctx, r.sdk)
		if err != nil {
			return "", "", err
		}
		for _, t := range []string{"v" + r.version, r.version} {
			if _, ok := tags[t]; ok {
				return t, "", nil
			}
		}
		return "", fmt.Sprintf("it backfills %s, which has no release tag in %s", r.version, r.sdk), nil
	}
	return "", fmt.Sprintf("it came from a %s run: only a release tag's push or a backfill carries a capture", a.Event), nil
}

func (j *job) tagsOf(ctx context.Context, sdk string) (map[string]string, error) {
	if tags, ok := j.tags[sdk]; ok {
		return tags, nil
	}
	list, err := j.c.Tags(ctx, sdk)
	if err != nil {
		return nil, err
	}
	tags := map[string]string{}
	for _, t := range list {
		tags[t.Name] = t.Commit
	}
	j.tags[sdk] = tags
	return tags, nil
}

// fetch downloads the artifact and reads the release's files from it, or says why they aren't
// the release's capture.
func (j *job) fetch(ctx context.Context, r rel, a gh.Artifact) (map[string][]byte, string, error) {
	const tooLarge = "its zip is over 1 MiB"
	if a.Size > maxBytes {
		return nil, tooLarge, nil
	}
	data, err := j.c.DownloadArtifact(ctx, r.sdk, a.ID, maxBytes)
	if errors.Is(err, gh.ErrArtifactTooLarge) {
		return nil, tooLarge, nil
	}
	if err != nil {
		return nil, "", err
	}
	files, why := unpack(r, data)
	return files, why, nil
}

// unpack reads the release's files from an artifact's zip: exactly the files its capture has, at
// the zip's root and under 1 MiB in all, with capture.json naming the release, or for the pointer
// SDK a bundles.json naming the releases it bundles. Otherwise it says why they aren't.
func unpack(r rel, data []byte) (map[string][]byte, string) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Sprintf("it isn't a zip archive: %v", err)
	}
	want := r.files()
	seen := map[string]bool{}
	var unknown []string
	for _, f := range zr.File {
		if seen[f.Name] {
			return nil, fmt.Sprintf("it holds %s twice", code(f.Name))
		}
		seen[f.Name] = true
		if !slices.Contains(want, f.Name) {
			unknown = append(unknown, code(f.Name))
		}
	}
	if len(unknown) > 0 {
		belongs := "doesn't belong"
		if len(unknown) > 1 {
			belongs = "don't belong"
		}
		return nil, fmt.Sprintf("it holds %s, which %s in %s's %s", and(unknown), belongs, r.sdk, r.kind())
	}
	var missing []string
	for _, name := range want {
		if !seen[name] {
			missing = append(missing, code(name))
		}
	}
	if len(missing) > 0 {
		return nil, "it lacks " + and(missing)
	}

	files := map[string][]byte{}
	total := 0
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Sprintf("it can't be unzipped: %v", err)
		}
		// Read no further than the budget allows: what's past it doesn't matter.
		b, err := io.ReadAll(io.LimitReader(rc, int64(maxBytes-total)))
		rc.Close()
		if err != nil {
			return nil, fmt.Sprintf("it can't be unzipped: %v", err)
		}
		if total += len(b); total >= maxBytes {
			return nil, "its files come to 1 MiB or more"
		}
		files[f.Name] = b
	}

	if r.sdk == pointerSDK {
		if !bundles(files["bundles.json"]) {
			return nil, "its `bundles.json` must give sdk-android's and sdk-ios's release versions, and nothing else"
		}
		return files, ""
	}
	var capture struct {
		SDK     string `json:"sdk"`
		Version string `json:"version"`
	}
	if !json.Valid(files["capture.json"]) {
		return nil, "its `capture.json` isn't valid JSON"
	}
	if json.Unmarshal(files["capture.json"], &capture) != nil {
		return nil, "its `capture.json` doesn't give its SDK and version as strings"
	}
	if capture.SDK != r.sdk {
		return nil, fmt.Sprintf("its `capture.json` names SDK %s, not %s", code(capture.SDK), r.sdk)
	}
	if capture.Version != r.version {
		return nil, fmt.Sprintf("its `capture.json` names version %s, not %s", code(capture.Version), r.version)
	}
	return files, ""
}

// bundles reports whether b gives exactly the sdk-android and sdk-ios releases bundled.
func bundles(b []byte) bool {
	var versions map[string]string
	if json.Unmarshal(b, &versions) != nil || len(versions) != 2 {
		return false
	}
	return releaseVersion.MatchString(versions["sdk-android"]) && releaseVersion.MatchString(versions["sdk-ios"])
}

// publish carries the artifact's capture: its files, on the release's branch off pug's main, in
// the pull request open from it, or in a new one labeled sdk-capture. GitHub signs the commit,
// since Leo makes it through the API. A branch someone else has committed to stays as it is, since
// they may have fixed the capture by hand: Leo says so on its pull request instead.
func (j *job) publish(ctx context.Context, r rel, a gh.Artifact, tag string, files map[string][]byte, open *gh.PR) error {
	b := syncpr.Branch{Repo: Repo, Name: r.branch(), Base: Base}
	tip, err := j.c.Branch(ctx, Repo, r.branch())
	if err != nil {
		return err
	}
	if tip != "" {
		others, err := j.c.CommitsByOthers(ctx, Repo, Base, r.branch())
		if err != nil {
			return err
		}
		if others {
			return b.LeaveAlone(ctx, j.c, open, gh.MarkerCaptureLocked, strconv.FormatInt(a.ID, 10), lockedComment(r, a))
		}
	}
	var changes []gh.Change
	for _, name := range r.files() {
		changes = append(changes, gh.Change{Path: r.dir() + "/" + name, Mode: "100644", Content: files[name]})
	}
	title := fmt.Sprintf("Add %s %s capture", r.sdk, r.version)
	return b.Publish(ctx, j.c, syncpr.Update{
		Parent:  j.main,
		Changes: changes,
		Message: fmt.Sprintf("%s\n\nRecorded by %s's SDK check, run %d, at tag %s.\n", title, r.sdk, a.RunID, tag),
		Title:   title,
		Body:    prBody(r, a, tag, files, changes),
		Tip:     tip,
		PR:      open,
		Labels:  []string{Label},
	})
}

func lockedComment(r rel, a gh.Artifact) string {
	return fmt.Sprintf("%s's check recorded %s again in [run %d](%s), as artifact %d, but someone else has committed to this branch, so I've left it alone. "+
		"To take that capture instead, close this pull request and delete the branch.", r.sdk, r.version, a.RunID, runLink(r.sdk, a.RunID), a.ID)
}

func prBody(r rel, a gh.Artifact, tag string, files map[string][]byte, changes []gh.Change) string {
	release := fmt.Sprintf("[%s](https://github.com/%s/%s/tree/%s)", r, gh.Org, r.sdk, tag)
	check := fmt.Sprintf("[its SDK check](%s)", runLink(r.sdk, a.RunID))
	var b strings.Builder
	if r.sdk == pointerSDK {
		var bundled map[string]string
		_ = json.Unmarshal(files["bundles.json"], &bundled) // unpack checked it
		fmt.Fprintf(&b, "Adds %s's pointer to the releases it bundles, sdk-android %s and sdk-ios %s, as %s recorded it. "+
			"pug's compatibility page reads it, and pug's checks replay those releases through their own captures.\n\n",
			release, bundled["sdk-android"], bundled["sdk-ios"], check)
	} else {
		fmt.Fprintf(&b, "Adds %s's capture, as %s recorded it: what the release sends a pug server, and what it expects back. "+
			"pug's SDK compatibility check replays every capture, so once this merges, a change that would break the release fails it.\n\n",
			release, check)
	}
	for _, ch := range changes {
		fmt.Fprintf(&b, "- `%s`\n", ch.Path)
	}
	b.WriteString("\nMerge this once pug's checks pass.")
	if r.sdk != pointerSDK {
		b.WriteString(" If they fail, either main already breaks this release, which needs fixing before the next server release, or the capture is wrong." +
			" A fixed capture comes from running the SDK's check again by hand, with `workflow_dispatch` and this version, and I'll move this branch to it.")
	} else {
		b.WriteString(" If the SDK's check records this release again, I'll move this branch to the newer pointer.")
	}
	b.WriteString(" Until this merges, a server release stops at `pending-captures`, unless this is labeled `capture-deferred`.\n\n")
	b.WriteString(gh.Marker(gh.MarkerCapture, strconv.FormatInt(a.ID, 10)))
	return b.String()
}

func (j *job) reject(sdk string, arts []gh.Artifact, why string) {
	for _, a := range arts {
		j.rejected = append(j.rejected, rejection{sdk: sdk, a: a, why: why})
	}
}

func (j *job) fail(where string, err error) {
	j.failed = append(j.failed, failure{where: where, err: err})
}

// summary lists the rejected artifacts and the API errors for the failure issue. What came from
// an artifact or a run is quoted, and the whole has its comment openers broken, since Leo trusts
// a marker anywhere in its own issue.
func (j *job) summary() string {
	var b strings.Builder
	if len(j.rejected) > 0 {
		b.WriteString("I left these SDK captures out of pug:\n\n")
		for _, r := range j.rejected {
			fmt.Fprintf(&b, "- %s (artifact %d) from [%s's run %d](%s): %s.\n", code(r.a.Name), r.a.ID, r.sdk, r.a.RunID, runLink(r.sdk, r.a.RunID), r.why)
		}
		b.WriteString("\n")
	}
	if len(j.failed) > 0 {
		b.WriteString("I couldn't finish looking:\n\n")
		for _, f := range j.failed {
			fmt.Fprintf(&b, "- %s\n", strings.ReplaceAll(f.err.Error(), "\n", "; "))
		}
		b.WriteString("\n")
	}
	b.WriteString("An artifact lasts 90 days, and I look at them every 15 minutes. To replace a rejected capture, fix what's wrong " +
		"and run the SDK's check again by hand, with `workflow_dispatch` and the version.")
	return gh.Unmarked(b.String())
}

// key names what the issue reports: the rejected artifacts, by SDK and id, and the repos where
// something failed, in any order. A person who closes the issue isn't asked again until another
// artifact is rejected or something fails elsewhere.
func (j *job) key() string {
	var parts []string
	for _, r := range j.rejected {
		parts = append(parts, fmt.Sprintf("%s artifact %d", r.sdk, r.a.ID))
	}
	for _, f := range j.failed {
		parts = append(parts, f.where+" failed")
	}
	slices.Sort(parts)
	sum := sha256.Sum256([]byte(strings.Join(slices.Compact(parts), "\n")))
	return hex.EncodeToString(sum[:])
}

// rel is one release of an SDK.
type rel struct{ sdk, version string }

func (r rel) String() string { return r.sdk + " " + r.version }
func (r rel) dir() string    { return Dir + "/" + r.sdk + "/" + r.version }
func (r rel) branch() string { return "leo/capture-" + r.sdk + "-" + r.version }

// files are the names of what the release's capture holds, sorted.
func (r rel) files() []string {
	if r.sdk == pointerSDK {
		return []string{"bundles.json"}
	}
	return []string{"capture.json", "descriptors.binpb.gz", "readable.json"}
}

func (r rel) kind() string {
	if r.sdk == pointerSDK {
		return "pointer"
	}
	return "capture"
}

func runLink(sdk string, id int64) string {
	return fmt.Sprintf("https://github.com/%s/%s/actions/runs/%d", gh.Org, sdk, id)
}

// code renders text from an artifact or a run as inline code. Anything but plain text is quoted,
// its backticks escaped, so it can't end the code or the list item it's in.
func code(s string) string {
	if !plain.MatchString(s) {
		s = strings.ReplaceAll(strconv.QuoteToASCII(s), "`", `\x60`)
	}
	return "`" + s + "`"
}

// and joins items for a sentence: "a", "a and b", "a, b and c".
func and(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
