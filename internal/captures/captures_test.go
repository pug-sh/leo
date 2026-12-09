package captures

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

const (
	pugMain = "1111111111111111111111111111111111111111"
	tagged  = "2222222222222222222222222222222222222222"
	moved   = "3333333333333333333333333333333333333333"
	leoRun  = "https://github.com/pug-sh/leo/actions/runs/1"

	v020        = "sdk-capture-sdk-browser-0.2.0"
	issueOpened = `dry-run: pug: open issue "SDK capture import failed"`
)

// fake is GitHub as one run of the job finds it: pug's main at pugMain, Leo's issues in pug, and
// what a test adds of the SDK repos and of pug. ghtest fails a test on a request it has no answer
// for, so a test that leaves out a zip or a repo's tags also checks that the job never asked.
type fake struct {
	t *testing.T
	s *ghtest.Server
}

func newFake(t *testing.T, issues string) *fake {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/pug/git/ref/heads/main", 200, `{"object": {"sha": "`+pugMain+`"}}`)
	s.REST("GET", "/repos/pug-sh/pug/issues", 200, issues)
	return &fake{t: t, s: s}
}

// run runs the job over repos, in a dry run.
func (f *fake) run(repos ...string) (string, error) {
	c, out := f.s.Client(true)
	err := Run(context.Background(), c, repos, leoRun)
	return out.String(), err
}

// art is a capture artifact in an SDK repo and the run that uploaded it, run 10 times its id
// unless set. Its zip, files packed at its root or raw bytes, is served only when it has one.
type art struct {
	id, run     int64
	name        string
	size        int64 // as listed; 0 lists the zip's size
	event       string
	branch, sha string
	fork        bool
	files       map[string]string
	raw         string
}

// artifacts serves repo's artifact listing, each artifact's run, and the zips there are.
func (f *fake) artifacts(repo string, arts ...art) {
	f.t.Helper()
	list := []string{}
	for _, a := range arts {
		if a.run == 0 {
			a.run = a.id * 10
		}
		zipped := a.raw
		if a.files != nil {
			zipped = zipOf(f.t, a.files)
		}
		if zipped != "" {
			f.s.Redirect(fmt.Sprintf("/repos/pug-sh/%s/actions/artifacts/%d/zip", repo, a.id), fmt.Sprintf("%s/storage/%s/%d", f.s.URL(), repo, a.id))
			f.s.REST("GET", fmt.Sprintf("/storage/%s/%d", repo, a.id), 200, zipped)
		}
		size := a.size
		if size == 0 {
			size = int64(len(zipped))
		}
		list = append(list, fmt.Sprintf(`{"id": %d, "name": %s, "size_in_bytes": %d, "expired": false, "workflow_run": {"id": %d}}`,
			a.id, jsonString(f.t, a.name), size, a.run))
		head := 7
		if a.fork {
			head = 8
		}
		f.s.REST("GET", fmt.Sprintf("/repos/pug-sh/%s/actions/runs/%d", repo, a.run), 200, fmt.Sprintf(
			`{"id": %d, "event": %q, "head_branch": %q, "head_sha": %q, "repository": {"id": 7}, "head_repository": {"id": %d}}`,
			a.run, a.event, a.branch, a.sha, head))
	}
	f.s.REST("GET", "/repos/pug-sh/"+repo+"/actions/artifacts", 200,
		fmt.Sprintf(`{"total_count": %d, "artifacts": [%s]}`, len(arts), strings.Join(list, ", ")))
}

// tags serves repo's tags, each name to its commit.
func (f *fake) tags(repo string, tags map[string]string) {
	nodes := []string{}
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		nodes = append(nodes, fmt.Sprintf(`{"name": %q, "target": {"__typename": "Commit", "oid": %q, "committedDate": "2026-12-01T00:00:00Z"}}`, name, tags[name]))
	}
	f.s.GraphQL("refs(refPrefix", map[string]string{"name": repo}, fmt.Sprintf(
		`{"repository": {"refs": {"nodes": [%s], "pageInfo": {"hasNextPage": false, "endCursor": "c0"}}}}`, strings.Join(nodes, ", ")))
}

// held serves the capture directories pug's main has for sdk. With none, pug has no directory
// for it.
func (f *fake) held(sdk string, versions ...string) {
	dir := Dir + "/" + sdk
	path := "/repos/pug-sh/pug/contents/" + dir + "?ref=" + pugMain
	if len(versions) == 0 {
		f.s.REST("GET", path, 404, `{"message": "Not Found"}`)
		return
	}
	var entries []string
	for _, v := range versions {
		entries = append(entries, fmt.Sprintf(`{"path": %q, "type": "dir", "sha": "dir-%s"}`, dir+"/"+v, v))
	}
	f.s.REST("GET", path, 200, "["+strings.Join(entries, ", ")+"]")
}

// prs serves the open and the closed pull requests from a release's branch, as JSON lists. An
// empty one isn't served.
func (f *fake) prs(sdk, version, open, closed string) {
	head := "pug-sh:leo/capture-" + sdk + "-" + version
	if open != "" {
		f.s.REST("GET", "/repos/pug-sh/pug/pulls?state=open&head="+head, 200, open)
	}
	if closed != "" {
		f.s.REST("GET", "/repos/pug-sh/pug/pulls?state=closed&head="+head, 200, closed)
	}
}

// publishable serves what a dry run reads to publish a release's branch: the branch, which
// doesn't exist yet, and pug's main.
func (f *fake) publishable(sdk, version string) {
	f.s.REST("GET", "/repos/pug-sh/pug/git/ref/heads/leo/capture-"+sdk+"-"+version, 404, `{"message": "Not Found"}`)
	f.s.REST("GET", "/repos/pug-sh/pug/compare/"+pugMain+"...main", 200, `{"status": "identical"}`)
	f.s.REST("GET", "/repos/pug-sh/pug/git/commits/"+pugMain, 200, `{"sha": "`+pugMain+`", "tree": {"sha": "maintree"}}`)
}

// branch serves a release's branch, its one commit by author, and what a dry run reads to
// publish on top of it.
func (f *fake) branch(sdk, version, author string) {
	b := "leo/capture-" + sdk + "-" + version
	f.s.REST("GET", "/repos/pug-sh/pug/git/ref/heads/"+b, 200, `{"object": {"sha": "4444444444444444444444444444444444444444"}}`)
	f.s.REST("GET", "/repos/pug-sh/pug/compare/main..."+b, 200, fmt.Sprintf(`{"commits": [{"sha": "4444444444444444444444444444444444444444", "author": {"login": %q}}]}`, author))
	f.s.REST("GET", "/repos/pug-sh/pug/compare/"+pugMain+"...main", 200, `{"status": "identical"}`)
	f.s.REST("GET", "/repos/pug-sh/pug/git/commits/"+pugMain, 200, `{"sha": "`+pugMain+`", "tree": {"sha": "maintree"}}`)
}

// prJSON is a pull request from a release's branch, by author, labeled sdk-capture, whose body
// says it carries artifact carried, or says nothing of it when that's 0.
func prJSON(t *testing.T, number int, author string, carried int64, merged bool) string {
	t.Helper()
	body := "Adds a capture."
	if carried != 0 {
		body += "\n\n" + gh.Marker(gh.MarkerCapture, fmt.Sprint(carried))
	}
	pr := map[string]any{"number": number, "user": map[string]string{"login": author}, "labels": []map[string]string{{"name": Label}}, "body": body}
	if merged {
		pr["merged_at"] = "2026-12-01T00:00:00Z"
	}
	b, err := json.Marshal(pr)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// newerCapture is a backfill of sdk-browser 0.2.0 that passes, newer than its release run's
// artifact, whose zip isn't served: what was decided on is never looked at again.
var newerCapture = []art{
	{id: 5, name: v020, event: "workflow_dispatch", branch: "main", sha: moved, files: captureFiles("sdk-browser", "0.2.0")},
	{id: 4, name: v020, event: "push", branch: "v0.2.0", sha: tagged},
}

// captureFiles is what a passing check of an SDK release keeps.
func captureFiles(sdk, version string) map[string]string {
	return map[string]string{
		"capture.json":         fmt.Sprintf(`{"format": 1, "sdk": %q, "version": %q, "exchanges": []}`, sdk, version),
		"descriptors.binpb.gz": "\x1f\x8b descriptors",
		"readable.json":        `{"exchanges": []}`,
	}
}

// with returns files with name holding body, or without name when body is "".
func with(files map[string]string, name, body string) map[string]string {
	files = maps.Clone(files)
	if body == "" {
		delete(files, name)
	} else {
		files[name] = body
	}
	return files
}

// zipOf packs files as upload-artifact does, each at the zip's root.
func zipOf(t *testing.T, files map[string]string) string {
	var pairs []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		pairs = append(pairs, name, files[name])
	}
	return zipEntries(t, pairs...)
}

// zipEntries packs name and body pairs in order, repeats included.
func zipEntries(t *testing.T, pairs ...string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := 0; i+1 < len(pairs); i += 2 {
		fw, err := w.Create(pairs[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(fw, pairs[i+1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func jsonString(t *testing.T, s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantLines(t *testing.T, out string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(out, line) {
			t.Errorf("output lacks %q:\n%s", line, out)
		}
	}
}

func TestOpensPR(t *testing.T) {
	f := newFake(t, `[]`)
	f.artifacts("sdk-browser", art{id: 4, name: v020, event: "push", branch: "v0.2.0", sha: tagged, files: captureFiles("sdk-browser", "0.2.0")})
	f.tags("sdk-browser", map[string]string{"v0.1.9": moved, "v0.2.0": tagged})
	f.held("sdk-browser", "0.1.9")
	f.prs("sdk-browser", "0.2.0", `[]`, `[]`)
	f.publishable("sdk-browser", "0.2.0")

	out, err := f.run("sdk-browser")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out,
		"dry-run: pug: write 3 changed files on top of tree maintree\n",
		`dry-run: pug: commit "Add sdk-browser 0.2.0 capture" on top of 11111111`+"\n",
		"dry-run: pug: create branch leo/capture-sdk-browser-0.2.0 at the new commit\n",
		`dry-run: pug: open pull request "Add sdk-browser 0.2.0 capture" from leo/capture-sdk-browser-0.2.0`+"\n",
		"[sdk-browser 0.2.0](https://github.com/pug-sh/sdk-browser/tree/v0.2.0)",
		"[its SDK check](https://github.com/pug-sh/sdk-browser/actions/runs/40)",
		"    | - `testdata/sdk-captures/sdk-browser/0.2.0/capture.json`\n",
		"    | - `testdata/sdk-captures/sdk-browser/0.2.0/descriptors.binpb.gz`\n",
		"    | - `testdata/sdk-captures/sdk-browser/0.2.0/readable.json`\n",
		"Merge this once pug's checks pass.",
		"dry-run: pug: add label sdk-capture to the new pull request\n",
		"    | <!-- leo:capture 4 -->\n",
	)
	if strings.Contains(out, "open issue") {
		t.Errorf("opened an issue:\n%s", out)
	}
}

func TestSkips(t *testing.T) {
	const leo = `"user": {"login": "leo-the-pug[bot]"}, "labels": [{"name": "sdk-capture"}], "body": "Adds a capture.\n\n<!-- leo:capture 4 -->"`
	for _, tt := range []struct {
		name         string
		held         []string
		open, closed string
		want         string
	}{
		{"pug's main has it", []string{"0.1.9", "0.2.0"}, "", "", "pug: main already has sdk-browser 0.2.0's capture\n"},
		{"an open pull request", nil, `[{"number": 12, ` + leo + `}]`, "", "pug: #12 already carries sdk-browser 0.2.0's capture\n"},
		{"a pull request someone closed", nil, `[]`, `[{"number": 11, ` + leo + `}]`,
			"pug: someone closed #11, sdk-browser 0.2.0's capture, so I've left it out\n"},
		// A major's captures go when it retires, and its releases' artifacts may outlive them.
		{"a merged pull request", nil, `[]`, `[{"number": 11, ` + leo + `, "merged_at": "2026-12-01T00:00:00Z"}]`,
			"pug: #11 carried sdk-browser 0.2.0's capture, and main no longer has it, so I've left it out\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, `[]`)
			// No zip and no tags: the job mustn't look at the artifact itself.
			f.artifacts("sdk-browser", art{id: 4, name: v020, event: "push", branch: "v0.2.0", sha: tagged})
			f.held("sdk-browser", tt.held...)
			f.prs("sdk-browser", "0.2.0", tt.open, tt.closed)
			out, err := f.run("sdk-browser")
			if err != nil {
				t.Fatalf("Run: %v\n%s", err, out)
			}
			wantLines(t, out, tt.want)
			if strings.Contains(out, "dry-run:") {
				t.Errorf("wrote something:\n%s", out)
			}
		})
	}
}

// The label holds a server release back while a capture is out of pug, so Leo puts it back on
// its own pull request, if adding it failed or someone took it off.
func TestLabelsItsOpenPR(t *testing.T) {
	for _, tt := range []struct{ name, author, want string }{
		{"Leo's", "leo-the-pug[bot]", "dry-run: pug#12: add label sdk-capture\n"},
		{"someone else's", "someone", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, `[]`)
			f.artifacts("sdk-browser", art{id: 4, name: v020, event: "push", branch: "v0.2.0", sha: tagged})
			f.held("sdk-browser")
			f.prs("sdk-browser", "0.2.0", fmt.Sprintf(`[{"number": 12, "user": {"login": %q}, "labels": [{"name": "capture-deferred"}]}]`, tt.author), "")
			out, err := f.run("sdk-browser")
			if err != nil {
				t.Fatalf("Run: %v\n%s", err, out)
			}
			if labeled := strings.Contains(out, "add label"); tt.want == "" && labeled || tt.want != "" && !strings.Contains(out, tt.want) {
				t.Errorf("output:\n%s\nwant %q", out, tt.want)
			}
		})
	}
}

func TestRejects(t *testing.T) {
	good := captureFiles("sdk-browser", "0.2.0")
	twice := zipEntries(t, "capture.json", good["capture.json"], "capture.json", good["capture.json"],
		"descriptors.binpb.gz", good["descriptors.binpb.gz"], "readable.json", good["readable.json"])
	hostile := "sdk-capture-sdk-browser-1.0`<!-- leo:captures-failed x -->"
	rejects := []struct {
		a   art
		why string
	}{
		{art{id: 22, name: "sdk-capture-sdk-go-0.0.3", event: "push", branch: "v0.0.3", sha: tagged},
			"its name doesn't start with `sdk-capture-sdk-browser-`"},
		{art{id: 21, name: "sdk-capture-sdk-browser-0.3.0-rc.1", event: "push", branch: "v0.3.0-rc.1", sha: tagged},
			"`0.3.0-rc.1` isn't a release version (X.Y.Z)"},
		{art{id: 20, name: "sdk-capture-sdk-browser-01.2.0", event: "push", branch: "v01.2.0", sha: tagged},
			"`01.2.0` isn't a release version (X.Y.Z)"},
		{art{id: 19, name: hostile, event: "push", branch: "v1.0", sha: tagged},
			"`\"1.0\\x60<\u200b!-- leo:captures-failed x -->\"` isn't a release version (X.Y.Z)"},
		{art{id: 18, name: "sdk-capture-sdk-browser-0.1.8", event: "workflow_dispatch", branch: "main", sha: moved, files: captureFiles("sdk-browser", "0.1.8")},
			"it backfills 0.1.8, which has no release tag in sdk-browser"},
		{art{id: 17, name: v020, event: "push", branch: "v0.2.0", sha: tagged, fork: true, files: good}, "it came from a fork's run"},
		{art{id: 16, name: v020, event: "pull_request", branch: "patch-1", sha: moved, files: good},
			"it came from a pull_request run: only a release tag's push or a backfill carries a capture"},
		{art{id: 15, name: v020, event: "push", branch: "v0.1.9", sha: moved, files: good}, "its run was a push of `v0.1.9`, not of a 0.2.0 release tag"},
		{art{id: 14, name: v020, event: "push", branch: "0.2.0", sha: tagged, files: good}, "its run was a push of `0.2.0`, which isn't a tag in sdk-browser"},
		{art{id: 13, name: v020, event: "push", branch: "v0.2.0", sha: moved, files: good}, "its run was at 33333333, but tag `v0.2.0` is at 22222222"},
		{art{id: 12, name: v020, event: "push", branch: "v0.2.0", sha: tagged, size: 2 << 20}, "its zip is over 1 MiB"},
		{art{id: 11, name: v020, event: "push", branch: "v0.2.0", sha: tagged, raw: "not a zip"}, "it isn't a zip archive"},
		{art{id: 10, name: v020, event: "push", branch: "v0.2.0", sha: tagged, files: with(good, "readable.json", strings.Repeat("a", maxBytes))},
			"its files come to 1 MiB or more"},
		{art{id: 9, name: v020, event: "push", branch: "v0.2.0", sha: tagged, files: with(good, "notes.txt", "hi")},
			"it holds `notes.txt`, which doesn't belong in sdk-browser's capture"},
		{art{id: 8, name: v020, event: "push", branch: "v0.2.0", sha: tagged, files: with(good, "bundles.json", "{}")},
			"it holds `bundles.json`, which doesn't belong in sdk-browser's capture"},
		{art{id: 7, name: v020, event: "push", branch: "v0.2.0", sha: tagged, files: with(good, "readable.json", "")}, "it lacks `readable.json`"},
		{art{id: 6, name: v020, event: "push", branch: "v0.2.0", sha: tagged, raw: twice}, "it holds `capture.json` twice"},
		{art{id: 5, name: v020, event: "push", branch: "v0.2.0", sha: tagged, files: with(good, "capture.json", "not JSON")},
			"its `capture.json` isn't valid JSON"},
		{art{id: 4, name: v020, event: "push", branch: "v0.2.0", sha: tagged, files: captureFiles("sdk-go", "0.2.0")},
			"its `capture.json` names SDK `sdk-go`, not sdk-browser"},
		{art{id: 3, name: v020, event: "push", branch: "v0.2.0", sha: tagged, files: captureFiles("sdk-browser", "0.1.9")},
			"its `capture.json` names version `0.1.9`, not 0.2.0"},
	}
	f := newFake(t, `[]`)
	var arts []art
	for _, r := range rejects {
		arts = append(arts, r.a)
	}
	f.artifacts("sdk-browser", arts...)
	f.tags("sdk-browser", map[string]string{"v0.1.9": moved, "v0.2.0": tagged})
	f.held("sdk-browser")
	f.prs("sdk-browser", "0.1.8", `[]`, `[]`)
	f.prs("sdk-browser", "0.2.0", `[]`, `[]`)

	out, err := f.run("sdk-browser")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out, issueOpened+"\n")
	for _, r := range rejects {
		name := "`" + r.a.name + "`"
		if r.a.name == hostile {
			// Quoted, its backtick escaped and its comment opener broken, so it can neither end
			// its code span nor pass for Leo's marker.
			name = "`\"sdk-capture-sdk-browser-1.0\\x60<\u200b!-- leo:captures-failed x -->\"`"
		}
		run := r.a.id * 10
		wantLines(t, out, fmt.Sprintf("    | - %s (artifact %d) from [sdk-browser's run %d](https://github.com/pug-sh/sdk-browser/actions/runs/%d): %s",
			name, r.a.id, run, run, r.why))
	}
	if n := strings.Count(out, "<!--"); n != 1 {
		t.Errorf("the issue has %d comment openers, want only its marker's:\n%s", n, out)
	}
	if strings.Contains(out, "open pull request") {
		t.Errorf("opened a pull request:\n%s", out)
	}
}

// A release's newest artifact that passes is the one carried, past newer ones rejected, and an
// older one is never downloaded.
func TestCarriesTheNewestGoodOne(t *testing.T) {
	good := captureFiles("sdk-browser", "0.2.0")
	f := newFake(t, `[]`)
	f.artifacts("sdk-browser",
		art{id: 6, name: v020, event: "push", branch: "v0.2.0", sha: tagged, fork: true, files: good},
		art{id: 5, name: v020, event: "workflow_dispatch", branch: "main", sha: moved, files: good},
		art{id: 4, name: v020, event: "push", branch: "v0.2.0", sha: tagged},
	)
	f.tags("sdk-browser", map[string]string{"v0.2.0": tagged})
	f.held("sdk-browser")
	f.prs("sdk-browser", "0.2.0", `[]`, `[]`)
	f.publishable("sdk-browser", "0.2.0")

	out, err := f.run("sdk-browser")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out,
		`dry-run: pug: open pull request "Add sdk-browser 0.2.0 capture"`,
		"[its SDK check](https://github.com/pug-sh/sdk-browser/actions/runs/50)",
		issueOpened,
		"    | - `sdk-capture-sdk-browser-0.2.0` (artifact 6) from [sdk-browser's run 60](https://github.com/pug-sh/sdk-browser/actions/runs/60): it came from a fork's run.",
	)
}

func TestFailureIssueCloses(t *testing.T) {
	issue := fmt.Sprintf(`[{"number": 9, "state": "open", "title": "SDK capture import failed", "user": {"login": "leo-the-pug[bot]"}, "body": %s}]`,
		jsonString(t, "Earlier.\n\n"+gh.Marker(gh.MarkerCapturesFailed, "abc")))
	f := newFake(t, issue)
	f.artifacts("sdk-browser")
	out, err := f.run("sdk-browser")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out, "dry-run: pug#9: close\n")
}

// A person who closes the issue isn't asked again about the same artifacts, in whatever order
// they're listed, only once another is rejected.
func TestClosedIssueStaysClosed(t *testing.T) {
	fork := art{id: 6, name: v020, event: "push", branch: "v0.2.0", sha: tagged, fork: true}
	pull := art{id: 5, name: v020, event: "pull_request", branch: "patch-1", sha: moved}
	setup := func(t *testing.T, issues string, arts ...art) *fake {
		f := newFake(t, issues)
		f.artifacts("sdk-browser", arts...)
		f.held("sdk-browser")
		f.prs("sdk-browser", "0.2.0", `[]`, `[]`)
		f.s.REST("GET", "/repos/pug-sh/pug/issues/9", 200, `{"number": 9, "state": "closed", "closed_by": {"login": "someone"}}`)
		return f
	}
	out, err := setup(t, `[]`, fork, pull).run("sdk-browser")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	args, ok := gh.ParseMarker(out, gh.MarkerCapturesFailed)
	if !ok || len(args) != 1 {
		t.Fatalf("no key in the issue:\n%s", out)
	}
	closed := fmt.Sprintf(`[{"number": 9, "state": "closed", "title": "SDK capture import failed", "user": {"login": "leo-the-pug[bot]"}, "body": %s}]`,
		jsonString(t, "Earlier.\n\n"+gh.Marker(gh.MarkerCapturesFailed, args[0])))

	out, err = setup(t, closed, pull, fork).run("sdk-browser")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out, "pug: someone closed #9")
	if strings.Contains(out, "open issue") {
		t.Errorf("opened the issue again about the same artifacts:\n%s", out)
	}

	another := art{id: 7, name: v020, event: "push", branch: "v0.2.0", sha: tagged, fork: true}
	out, err = setup(t, closed, another, fork, pull).run("sdk-browser")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out, issueOpened)
}

func TestIOSTagHasNoV(t *testing.T) {
	f := newFake(t, `[]`)
	f.artifacts("sdk-ios", art{id: 4, name: "sdk-capture-sdk-ios-0.2.0", event: "push", branch: "0.2.0", sha: tagged, files: captureFiles("sdk-ios", "0.2.0")})
	f.tags("sdk-ios", map[string]string{"0.2.0": tagged})
	f.held("sdk-ios")
	f.prs("sdk-ios", "0.2.0", `[]`, `[]`)
	f.publishable("sdk-ios", "0.2.0")

	out, err := f.run("sdk-ios")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out,
		`dry-run: pug: open pull request "Add sdk-ios 0.2.0 capture" from leo/capture-sdk-ios-0.2.0`,
		"[sdk-ios 0.2.0](https://github.com/pug-sh/sdk-ios/tree/0.2.0)",
		"    | - `testdata/sdk-captures/sdk-ios/0.2.0/capture.json`\n",
	)
}

func TestBackfillDispatch(t *testing.T) {
	f := newFake(t, `[]`)
	f.artifacts("sdk-go", art{id: 4, name: "sdk-capture-sdk-go-0.0.3", event: "workflow_dispatch", branch: "fix-the-check", sha: moved, files: captureFiles("sdk-go", "0.0.3")})
	f.tags("sdk-go", map[string]string{"v0.0.3": tagged})
	f.held("sdk-go", "0.0.4")
	f.prs("sdk-go", "0.0.3", `[]`, `[]`)
	f.publishable("sdk-go", "0.0.3")

	out, err := f.run("sdk-go")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out,
		`dry-run: pug: open pull request "Add sdk-go 0.0.3 capture" from leo/capture-sdk-go-0.0.3`,
		"[sdk-go 0.0.3](https://github.com/pug-sh/sdk-go/tree/v0.0.3)",
		"[its SDK check](https://github.com/pug-sh/sdk-go/actions/runs/40)",
	)
}

func TestReactNativePointer(t *testing.T) {
	f := newFake(t, `[]`)
	f.artifacts("sdk-react-native", art{id: 4, name: "sdk-capture-sdk-react-native-0.1.1", event: "push", branch: "v0.1.1", sha: tagged,
		files: map[string]string{"bundles.json": `{"sdk-android": "0.3.0", "sdk-ios": "0.2.0"}` + "\n"}})
	f.tags("sdk-react-native", map[string]string{"v0.1.1": tagged})
	f.held("sdk-react-native")
	f.prs("sdk-react-native", "0.1.1", `[]`, `[]`)
	f.publishable("sdk-react-native", "0.1.1")

	out, err := f.run("sdk-react-native")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out,
		"dry-run: pug: write 1 changed files on top of tree maintree\n",
		`dry-run: pug: open pull request "Add sdk-react-native 0.1.1 capture" from leo/capture-sdk-react-native-0.1.1`,
		"sdk-android 0.3.0 and sdk-ios 0.2.0",
		"    | - `testdata/sdk-captures/sdk-react-native/0.1.1/bundles.json`\n",
		"dry-run: pug: add label sdk-capture to the new pull request\n",
	)
}

func TestReactNativeRejects(t *testing.T) {
	const name = "sdk-capture-sdk-react-native-0.1.1"
	const why = "its `bundles.json` must give sdk-android's and sdk-ios's release versions, and nothing else"
	rejects := []struct {
		a   art
		why string
	}{
		{art{id: 5, files: captureFiles("sdk-react-native", "0.1.1")},
			"it holds `capture.json`, `descriptors.binpb.gz` and `readable.json`, which don't belong in sdk-react-native's pointer"},
		{art{id: 4, files: map[string]string{"bundles.json": `{"sdk-android": "0.3.0", "sdk-ios": "0.2.0", "sdk-go": "0.0.3"}`}}, why},
		{art{id: 3, files: map[string]string{"bundles.json": `{"sdk-android": "0.3", "sdk-ios": "0.2.0"}`}}, why},
		{art{id: 2, files: map[string]string{"bundles.json": `{"sdk-android": "0.3.0"}`}}, why},
		{art{id: 1, files: map[string]string{"bundles.json": `["0.3.0", "0.2.0"]`}}, why},
	}
	f := newFake(t, `[]`)
	var arts []art
	for _, r := range rejects {
		a := r.a
		a.name, a.event, a.branch, a.sha = name, "push", "v0.1.1", tagged
		arts = append(arts, a)
	}
	f.artifacts("sdk-react-native", arts...)
	f.tags("sdk-react-native", map[string]string{"v0.1.1": tagged})
	f.held("sdk-react-native")
	f.prs("sdk-react-native", "0.1.1", `[]`, `[]`)

	out, err := f.run("sdk-react-native")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	for _, r := range rejects {
		wantLines(t, out, fmt.Sprintf("(artifact %d) from [sdk-react-native's run %d](https://github.com/pug-sh/sdk-react-native/actions/runs/%d): %s.",
			r.a.id, r.a.id*10, r.a.id*10, r.why))
	}
	if strings.Contains(out, "open pull request") {
		t.Errorf("opened a pull request:\n%s", out)
	}
}

// An API error is reported in the issue too, and Run returns it, after looking at every repo.
func TestAPIErrors(t *testing.T) {
	f := newFake(t, `[]`)
	f.artifacts("sdk-browser", art{id: 4, name: v020, event: "push", branch: "v0.2.0", sha: tagged})
	f.s.REST("GET", "/repos/pug-sh/sdk-browser/actions/artifacts/4/zip", 410, `{"message": "Artifact has expired"}`)
	f.tags("sdk-browser", map[string]string{"v0.2.0": tagged})
	f.held("sdk-browser")
	f.prs("sdk-browser", "0.2.0", `[]`, `[]`)
	f.s.REST("GET", "/repos/pug-sh/sdk-go/actions/artifacts", 502, `{"message": "Server Error"}`)

	out, err := f.run("sdk-browser", "sdk-go")
	for _, want := range []string{"sdk-browser: download artifact 4", "sdk-go: list artifacts"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Run = %v, want an error with %q", err, want)
		}
		wantLines(t, out, "    | - "+want)
	}
	wantLines(t, out, issueOpened, "[The run]("+leoRun+")")
}

func TestSDKRepos(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/orgs/pug-sh/repos", 200, `[
	  {"name": "pug", "visibility": "public", "topics": ["go"]},
	  {"name": "sdk-ios", "visibility": "public", "topics": ["pug-sdk", "swift"]},
	  {"name": "sdk-go", "visibility": "public", "topics": ["pug-sdk"]}]`)
	c, _ := s.Client(true)
	got, err := SDKRepos(context.Background(), c)
	if err != nil || !slices.Equal(got, []string{"sdk-go", "sdk-ios"}) {
		t.Errorf("SDKRepos = %v, %v", got, err)
	}
}

// An open pull request follows the newest capture that passes: a newer run of the check, such as a
// backfill after a capture bug, moves its branch, and its body names the new run.
func TestFollowsANewerCapture(t *testing.T) {
	f := newFake(t, `[]`)
	f.artifacts("sdk-browser", newerCapture...)
	f.tags("sdk-browser", map[string]string{"v0.2.0": tagged})
	f.held("sdk-browser")
	f.prs("sdk-browser", "0.2.0", "["+prJSON(t, 12, gh.BotLogin, 4, false)+"]", "")
	f.branch("sdk-browser", "0.2.0", gh.BotLogin)

	out, err := f.run("sdk-browser")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out,
		"dry-run: pug: write 3 changed files on top of tree maintree\n",
		"dry-run: pug: force leo/capture-sdk-browser-0.2.0 to the new commit\n",
		`dry-run: pug#12: update to "Add sdk-browser 0.2.0 capture"`+"\n",
		"[its SDK check](https://github.com/pug-sh/sdk-browser/actions/runs/50)",
		"    | <!-- leo:capture 5 -->\n",
	)
	for _, unwanted := range []string{"open pull request", "add label", "open issue"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("output has %q:\n%s", unwanted, out)
		}
	}
}

// A person's close, or a merge whose capture left main since, holds only for the capture that pull
// request carried: a newer one that passes gets a pull request of its own.
func TestCarriesANewerCaptureAfterAClose(t *testing.T) {
	for _, tt := range []struct {
		name   string
		merged bool
	}{{"closed", false}, {"merged", true}} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, `[]`)
			f.artifacts("sdk-browser", newerCapture...)
			f.tags("sdk-browser", map[string]string{"v0.2.0": tagged})
			f.held("sdk-browser")
			f.prs("sdk-browser", "0.2.0", `[]`, "["+prJSON(t, 11, gh.BotLogin, 4, tt.merged)+"]")
			f.publishable("sdk-browser", "0.2.0")

			out, err := f.run("sdk-browser")
			if err != nil {
				t.Fatalf("Run: %v\n%s", err, out)
			}
			wantLines(t, out,
				`dry-run: pug: open pull request "Add sdk-browser 0.2.0 capture" from leo/capture-sdk-browser-0.2.0`+"\n",
				"dry-run: pug: add label sdk-capture to the new pull request\n",
				"    | <!-- leo:capture 5 -->\n",
			)
		})
	}
}

// Someone may fix a capture by hand on Leo's branch, so a newer capture doesn't move a branch with
// their commits on it: Leo says so on the pull request, once for each capture.
func TestLeavesABranchSomeoneCommittedTo(t *testing.T) {
	for _, tt := range []struct{ name, comments, want, unwanted string }{
		{"first time", `[]`, `dry-run: pug#12: comment "sdk-browser's check recorded 0.2.0 again`, "open issue"},
		{"said so already", `[{"user": {"login": "leo-the-pug[bot]"}, "body": "<!-- leo:capture-locked 5 -->"}]`,
			"pug: leo/capture-sdk-browser-0.2.0 has commits from someone else, so I've left it alone, as I said on #12\n",
			"dry-run: pug#12: comment"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, `[]`)
			f.artifacts("sdk-browser", newerCapture...)
			f.tags("sdk-browser", map[string]string{"v0.2.0": tagged})
			f.held("sdk-browser")
			f.prs("sdk-browser", "0.2.0", "["+prJSON(t, 12, gh.BotLogin, 4, false)+"]", "")
			f.branch("sdk-browser", "0.2.0", "someone")
			f.s.REST("GET", "/repos/pug-sh/pug/issues/12/comments", 200, tt.comments)

			out, err := f.run("sdk-browser")
			if err != nil {
				t.Fatalf("Run: %v\n%s", err, out)
			}
			wantLines(t, out, tt.want)
			for _, unwanted := range []string{"dry-run: pug: force", "dry-run: pug#12: update to", tt.unwanted} {
				if strings.Contains(out, unwanted) {
					t.Errorf("output has %q:\n%s", unwanted, out)
				}
			}
		})
	}
}

// A newer artifact that doesn't pass leaves the pull request as it is, and goes in the issue.
func TestReportsANewerArtifactThatFails(t *testing.T) {
	f := newFake(t, `[]`)
	f.artifacts("sdk-browser",
		art{id: 5, name: v020, event: "pull_request", branch: "fix-the-check", sha: moved},
		art{id: 4, name: v020, event: "push", branch: "v0.2.0", sha: tagged})
	f.held("sdk-browser")
	f.prs("sdk-browser", "0.2.0", "["+prJSON(t, 12, gh.BotLogin, 4, false)+"]", "")

	out, err := f.run("sdk-browser")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	wantLines(t, out, issueOpened,
		"(artifact 5) from [sdk-browser's run 50](https://github.com/pug-sh/sdk-browser/actions/runs/50): it came from a pull_request run")
	for _, unwanted := range []string{"force", "update to", "(artifact 4)"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("output has %q:\n%s", unwanted, out)
		}
	}
}

// Only Leo's own pull request says which capture it carried. Any other, or Leo's with its marker
// gone, holds the release as it is, however new the artifacts.
func TestUnreadablePRHoldsTheRelease(t *testing.T) {
	for _, tt := range []struct{ name, open, closed, want string }{
		{"Leo's open one without its marker", "[" + prJSON(t, 12, gh.BotLogin, 0, false) + "]", "",
			"pug: #12 already carries sdk-browser 0.2.0's capture\n"},
		{"someone else's open one", "[" + prJSON(t, 12, "someone", 4, false) + "]", "",
			"pug: #12 already carries sdk-browser 0.2.0's capture\n"},
		{"someone else's closed one", `[]`, "[" + prJSON(t, 11, "someone", 4, false) + "]",
			"pug: someone closed #11, sdk-browser 0.2.0's capture, so I've left it out\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, `[]`)
			// No zip and no tags: the job mustn't look at the artifacts.
			f.artifacts("sdk-browser",
				art{id: 5, name: v020, event: "workflow_dispatch", branch: "main", sha: moved},
				art{id: 4, name: v020, event: "push", branch: "v0.2.0", sha: tagged})
			f.held("sdk-browser")
			f.prs("sdk-browser", "0.2.0", tt.open, tt.closed)

			out, err := f.run("sdk-browser")
			if err != nil {
				t.Fatalf("Run: %v\n%s", err, out)
			}
			wantLines(t, out, tt.want)
			if strings.Contains(out, "dry-run:") {
				t.Errorf("wrote something:\n%s", out)
			}
		})
	}
}
