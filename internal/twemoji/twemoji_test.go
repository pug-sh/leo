package twemoji

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

const (
	tip       = "45edb5100000000000000000000000000000beef"
	branchTip = "1e0a000000000000000000000000000000000001"
	old       = "b6b55fef1e8636b540a6d016a4729ca8cdf2e60b"
	next      = "18a0000000000000000000000000000000000018"
	failedRun = "https://github.com/pug-sh/leo/actions/runs/1"

	listPath = "src/lib/twemoji-manifest.txt"
)

func svg(d string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 36"><path fill="#EF9645" d="` + d + `"/></svg>`
}

// noticeOf is the app's NOTICE.md as it names a release.
func noticeOf(tag, commit string) string {
	return "# Twemoji\n\nEvery SVG in this directory and in `flags/` is a Twemoji graphic, from the maintained fork at\n" +
		"https://github.com/jdecked/twemoji: release " + tag + ", commit `" + commit + "`.\n"
}

func blobSHA(content string) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00%s", len(content), content)
	return hex.EncodeToString(h.Sum(nil))
}

// svgs17 are v17.0.3's pictures, by file name: a rocket, India's flag, eye in speech bubble, and
// enough others to make a release.
func svgs17() map[string]string {
	svgs := map[string]string{
		"1f680.svg":            svg("M1 1h1"),
		"1f1ee-1f1f3.svg":      svg("M2 2h2"),
		"1f441-200d-1f5e8.svg": svg("M3 3h3"),
		"1f4ce.svg":            svg("M4 4h4"),
	}
	for i := range 4000 {
		svgs[fmt.Sprintf("%x.svg", 0x20000+i)] = svg("M0 0h" + strconv.Itoa(i))
	}
	return svgs
}

// svgs18 redraws the rocket and eye in speech bubble, drops the paperclip, and adds a distorted
// face, Sark's flag and England's, which isn't a country's.
func svgs18() map[string]string {
	svgs := svgs17()
	svgs["1f680.svg"] = svg("M1 1h9")
	svgs["1f441-200d-1f5e8.svg"] = svg("M3 3h9")
	delete(svgs, "1f4ce.svg")
	svgs["1fae8.svg"] = svg("M5 5h5")
	svgs["1f1e8-1f1f6.svg"] = svg("M6 6h6")
	svgs["1f3f4-e0067-e0062-e0065-e006e-e0067-e007f.svg"] = svg("M7 7h7")
	return svgs
}

// held is what the app holds at a commit: pictures by their path below public/twemoji, its list of
// emoji and its notice.
type held struct {
	pictures map[string]string
	list     string
	notice   string
}

// holding is the app with a release's pictures.
func holding(svgs map[string]string, notice string) held {
	h := held{pictures: map[string]string{}, notice: notice}
	stems := []string{"1f441-fe0f-200d-1f5e8-fe0f"}
	for name, content := range svgs {
		stems = append(stems, strings.TrimSuffix(name, ".svg"))
		if name == "1f1ee-1f1f3.svg" || name == "1f1e8-1f1f6.svg" {
			name = "flags/" + name
		}
		h.pictures[name] = content
	}
	h.pictures["1f441-fe0f-200d-1f5e8-fe0f.svg"] = svgs["1f441-200d-1f5e8.svg"]
	slices.Sort(stems)
	h.list = strings.Join(stems, "\n") + "\n"
	return h
}

func marshal(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type object = map[string]any

// fake is a server that answers for the app and Twemoji.
type fake struct {
	*ghtest.Server
	t *testing.T
}

// newFake serves an app whose main holds h, with no pull requests and no issues.
func newFake(t *testing.T, h held) fake {
	f := fake{ghtest.New(t), t}
	f.REST("GET", "/repos/pug-sh/app", 200, `{"default_branch": "main"}`)
	f.REST("GET", "/repos/pug-sh/app/git/ref/heads/main", 200, `{"object": {"sha": "`+tip+`"}}`)
	f.REST("GET", "/repos/pug-sh/app/git/ref/heads/leo/twemoji", 404, `{"message": "Not Found"}`)
	f.REST("GET", "/repos/pug-sh/app/pulls", 200, `[]`)
	f.REST("GET", "/repos/pug-sh/app/issues", 200, `[]`)
	f.REST("GET", "/repos/pug-sh/app/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	f.app(tip, h)
	return f
}

// app answers for the app at commit, which holds h.
func (f fake) app(commit string, h held) {
	f.REST("GET", "/repos/pug-sh/app/git/commits/"+commit, 200, marshal(f.t, object{"sha": commit, "tree": object{"sha": "root-" + commit}}))
	f.tree("root-"+commit, h.pictures)
	for name, content := range map[string]string{listPath: h.list, "public/twemoji/NOTICE.md": h.notice} {
		f.REST("GET", "/repos/pug-sh/app/contents/"+name+"?ref="+commit, 200, marshal(f.t, object{
			"type": "file", "path": name, "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(content)),
		}))
	}
}

// tree answers for the tree of the app that holds pictures.
func (f fake) tree(sha string, pictures map[string]string) {
	dir := func(name, sha string) object {
		return object{"path": name, "mode": "040000", "type": "tree", "sha": sha}
	}
	f.REST("GET", "/repos/pug-sh/app/git/trees/"+sha, 200, marshal(f.t, object{"tree": []object{dir("public", "public-"+sha)}}))
	f.REST("GET", "/repos/pug-sh/app/git/trees/public-"+sha, 200, marshal(f.t, object{"tree": []object{dir("twemoji", "twemoji-"+sha)}}))
	entries := []object{dir("flags", "flags-"+sha), {"path": "NOTICE.md", "mode": "100644", "type": "blob", "sha": "notice"}}
	for path, content := range pictures {
		entries = append(entries, object{"path": path, "mode": "100644", "type": "blob", "sha": blobSHA(content)})
	}
	f.REST("GET", "/repos/pug-sh/app/git/trees/twemoji-"+sha+"?recursive=1", 200, marshal(f.t, object{"tree": entries}))
}

// release answers for a release of Twemoji, the only one unless others are listed too.
func (f fake) release(tag, commit string, svgs map[string]string, others ...object) {
	f.REST("GET", "/repos/jdecked/twemoji/releases", 200, marshal(f.t, append(others, object{"tag_name": tag, "html_url": releaseURL(tag)})))
	f.REST("GET", "/repos/jdecked/twemoji/commits/refs/tags/"+tag, 200, commit)
	f.REST("GET", "/repos/jdecked/twemoji/git/commits/"+commit, 200, `{"tree": {"sha": "root"}}`)
	f.REST("GET", "/repos/jdecked/twemoji/git/trees/root", 200, `{"tree": [{"path": "assets", "mode": "040000", "type": "tree", "sha": "assets"}]}`)
	f.REST("GET", "/repos/jdecked/twemoji/git/trees/assets", 200, `{"tree": [{"path": "svg", "mode": "040000", "type": "tree", "sha": "svg"}]}`)
	var entries []object
	for name, content := range svgs {
		entries = append(entries, object{"path": name, "mode": "100755", "type": "blob", "sha": blobSHA(content)})
	}
	f.REST("GET", "/repos/jdecked/twemoji/git/trees/svg", 200, marshal(f.t, object{"tree": entries}))
}

// blobs answers for the content of the named pictures of a release. Without it, downloading one
// fails the test.
func (f fake) blobs(svgs map[string]string, names ...string) {
	for _, name := range names {
		f.REST("GET", "/repos/jdecked/twemoji/git/blobs/"+blobSHA(svgs[name]), 200, svgs[name])
	}
}

// changed18 are the files whose content v18.0.0 brings.
var changed18 = []string{"1f680.svg", "1f441-200d-1f5e8.svg", "1fae8.svg", "1f1e8-1f1f6.svg", "1f3f4-e0067-e0062-e0065-e006e-e0067-e007f.svg"}

func (f fake) run(dryRun bool) (string, error) {
	c, out := f.Client(dryRun)
	err := Run(context.Background(), c, failedRun)
	return strings.TrimSpace(out.String()), err
}

func releaseURL(tag string) string { return "https://github.com/jdecked/twemoji/releases/tag/" + tag }

func checkOutput(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

// v17.0.4 has v17.0.3's pictures, so there's nothing to sync, and nothing to download.
func TestRunWithoutChanges(t *testing.T) {
	f := newFake(t, holding(svgs17(), noticeOf("v17.0.3", old)))
	f.release("v17.0.4", next, svgs17())
	out, err := f.run(false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if want := "app: main has v17.0.4's pictures"; out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
}

func TestRunOpensPullRequest(t *testing.T) {
	f := newFake(t, holding(svgs17(), noticeOf("v17.0.3", old)))
	f.release("v18.0.0", next, svgs18())
	f.blobs(svgs18(), changed18...)
	after := holding(svgs18(), noticeOf("v18.0.0", next))
	f.REST("POST", "/repos/pug-sh/app/git/trees", 201, `{"sha": "newtree"}`)
	f.tree("newtree", after.pictures)
	f.REST("POST", "/repos/pug-sh/app/git/commits", 201, `{"sha": "c0ffee0000000000000000000000000000000000"}`)
	f.REST("POST", "/repos/pug-sh/app/git/refs", 201, `{}`)
	f.REST("POST", "/repos/pug-sh/app/pulls", 201, `{"number": 5, "html_url": "https://github.com/pug-sh/app/pull/5"}`)
	f.REST("POST", "/repos/pug-sh/app/labels", 201, `{}`)
	f.REST("POST", "/repos/pug-sh/app/issues/5/labels", 200, `[]`)
	out, err := f.run(false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var trees struct {
		BaseTree string `json:"base_tree"`
		Tree     []struct {
			Path    string  `json:"path"`
			Mode    string  `json:"mode"`
			Content *string `json:"content"`
		} `json:"tree"`
	}
	sent := f.Sent("POST", "/repos/pug-sh/app/git/trees")
	if len(sent) != 1 {
		t.Fatalf("%d calls to create a tree, want 1", len(sent))
	}
	if err := json.Unmarshal([]byte(sent[0]), &trees); err != nil {
		t.Fatal(err)
	}
	wrote := map[string]string{}
	for _, e := range trees.Tree {
		if e.Mode != "100644" {
			t.Errorf("%s has mode %s", e.Path, e.Mode)
		}
		wrote[e.Path] = "(deleted)"
		if e.Content != nil {
			wrote[e.Path] = *e.Content
		}
	}
	want := map[string]string{
		"public/twemoji/1f680.svg":                                     svg("M1 1h9"),
		"public/twemoji/1f441-200d-1f5e8.svg":                          svg("M3 3h9"),
		"public/twemoji/1f441-fe0f-200d-1f5e8-fe0f.svg":                svg("M3 3h9"),
		"public/twemoji/1f4ce.svg":                                     "(deleted)",
		"public/twemoji/1fae8.svg":                                     svg("M5 5h5"),
		"public/twemoji/flags/1f1e8-1f1f6.svg":                         svg("M6 6h6"),
		"public/twemoji/1f3f4-e0067-e0062-e0065-e006e-e0067-e007f.svg": svg("M7 7h7"),
		"public/twemoji/NOTICE.md":                                     after.notice,
		listPath:                                                       after.list,
	}
	if !maps.Equal(wrote, want) || trees.BaseTree != "root-"+tip {
		t.Errorf("wrote %q on %s", slices.Sorted(maps.Keys(wrote)), trees.BaseTree)
		for path := range want {
			if wrote[path] != want[path] {
				t.Errorf("%s = %q, want %q", path, wrote[path], want[path])
			}
		}
	}

	var commit struct {
		Message string   `json:"message"`
		Tree    string   `json:"tree"`
		Parents []string `json:"parents"`
	}
	if err := json.Unmarshal([]byte(f.Sent("POST", "/repos/pug-sh/app/git/commits")[0]), &commit); err != nil {
		t.Fatal(err)
	}
	if want := "Sync Twemoji to v18.0.0\n\nFrom https://github.com/jdecked/twemoji at " + next + ". New: 3, changed: 3, removed: 1.\n"; commit.Message != want ||
		commit.Tree != "newtree" || !slices.Equal(commit.Parents, []string{tip}) {
		t.Errorf("commit = %+v", commit)
	}

	var pr struct {
		Title string `json:"title"`
		Head  string `json:"head"`
		Base  string `json:"base"`
		Body  string `json:"body"`
	}
	if err := json.Unmarshal([]byte(f.Sent("POST", "/repos/pug-sh/app/pulls")[0]), &pr); err != nil {
		t.Fatal(err)
	}
	if pr.Title != "Sync Twemoji to v18.0.0" || pr.Head != "leo/twemoji" || pr.Base != "main" {
		t.Errorf("pull request %q from %s into %s", pr.Title, pr.Head, pr.Base)
	}
	if got := f.Sent("POST", "/repos/pug-sh/app/issues/5/labels"); len(got) != 1 || got[0] != `["leo","sync","twemoji"]`+"\n" {
		t.Errorf("labeled the pull request with %q", got)
	}
	img := func(url, stem string) string { return `<img src="` + url + `" width="24" alt="` + stem + `">` }
	after18 := func(file, stem string) string {
		return img("https://raw.githubusercontent.com/jdecked/twemoji/"+next+"/assets/svg/"+file, stem)
	}
	before := func(path, stem string) string {
		return img("https://raw.githubusercontent.com/pug-sh/app/"+tip+"/public/twemoji/"+path, stem)
	}
	wantBody := "Moves the app's emoji pictures to Twemoji [v18.0.0](" + releaseURL("v18.0.0") + "), at commit [`18a00000`](https://github.com/jdecked/twemoji/tree/" + next + "/assets/svg).\n\n" +
		"**New: 3**\n\n" +
		after18("1f3f4-e0067-e0062-e0065-e006e-e0067-e007f.svg", "1f3f4-e0067-e0062-e0065-e006e-e0067-e007f") + "\n" +
		after18("1fae8.svg", "1fae8") + "\n" +
		after18("1f1e8-1f1f6.svg", "1f1e8-1f1f6") + "\n\n" +
		"**Changed: 3**, before and after\n\n" +
		"- " + before("1f441-200d-1f5e8.svg", "1f441-200d-1f5e8") + " " + after18("1f441-200d-1f5e8.svg", "1f441-200d-1f5e8") + " `1f441-200d-1f5e8`\n" +
		"- " + before("1f441-fe0f-200d-1f5e8-fe0f.svg", "1f441-fe0f-200d-1f5e8-fe0f") + " " + after18("1f441-200d-1f5e8.svg", "1f441-fe0f-200d-1f5e8-fe0f") + " `1f441-fe0f-200d-1f5e8-fe0f`\n" +
		"- " + before("1f680.svg", "1f680") + " " + after18("1f680.svg", "1f680") + " `1f680`\n\n" +
		"**Removed: 1**\n\n" +
		"- `1f4ce`\n\n" +
		"The app's tests check the set. I'll update this branch when Twemoji's pictures change again."
	if pr.Body != wantBody {
		t.Errorf("body:\n%s\nwant:\n%s", pr.Body, wantBody)
	}
}

// A hand edit of a picture, or of the list alone, is undone at the release the notice names.
func TestRunUndoesHandEdits(t *testing.T) {
	for _, tt := range []struct {
		name string
		edit func(h *held)
		want []string
	}{
		{"a picture", func(h *held) { h.pictures["1f680.svg"] = svg("M9 9h9") },
			[]string{"write 1 changed files", "    | **Changed: 1**, before and after"}},
		{"a picture of one's own", func(h *held) { h.pictures["flags/pug.svg"] = svg("M9 9h9") },
			[]string{"write 1 changed files", "    | **Removed: 1**\n    | \n    | - `pug`"}},
		{"the list", func(h *held) { h.list += "pug\n" },
			[]string{"write 1 changed files", "    | No picture differs, only their list, `src/lib/twemoji-manifest.txt`."}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := holding(svgs17(), noticeOf("v17.0.3", old))
			tt.edit(&h)
			f := newFake(t, h)
			f.release("v17.0.3", old, svgs17())
			f.blobs(svgs17(), "1f680.svg")
			out, err := f.run(true)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			checkOutput(t, out, append(tt.want, `dry-run: app: open pull request "Sync Twemoji to v17.0.3" from leo/twemoji`)...)
		})
	}
}

// Leo reads the new tree back, and leaves it uncommitted unless it has exactly Twemoji's pictures.
func TestRunChecksWhatItWrote(t *testing.T) {
	f := newFake(t, holding(svgs17(), noticeOf("v17.0.3", old)))
	f.release("v18.0.0", next, svgs18())
	f.blobs(svgs18(), changed18...)
	f.REST("POST", "/repos/pug-sh/app/git/trees", 201, `{"sha": "newtree"}`)
	wrong := holding(svgs18(), "")
	wrong.pictures["1f680.svg"] = svg("M1 1h8")
	f.tree("newtree", wrong.pictures)
	f.REST("POST", "/repos/pug-sh/app/issues", 201, `{"number": 9, "html_url": "https://github.com/pug-sh/app/issues/9"}`)
	f.REST("POST", "/repos/pug-sh/app/labels", 201, `{}`)
	out, err := f.run(false)
	if err == nil || !strings.Contains(err.Error(), "GitHub holds other pictures than Twemoji's after my write, so I haven't committed them") {
		t.Errorf("Run = %v", err)
	}
	checkOutput(t, out, `app: open issue "Twemoji sync failed" labeled leo, sync failed, twemoji`)
	if got := f.Sent("POST", "/repos/pug-sh/app/issues"); len(got) != 1 || !strings.Contains(got[0], `"labels":["leo","sync failed","twemoji"]`) {
		t.Errorf("opened the issue with %q", got)
	}
}

func TestRunSettlesOnceMainHasThePictures(t *testing.T) {
	f := newFake(t, holding(svgs18(), noticeOf("v18.0.0", next)))
	f.release("v18.0.0", next, svgs18())
	f.REST("GET", "/repos/pug-sh/app/pulls", 200, `[{"number": 7, "title": "Sync Twemoji to v18.0.0", "user": {"login": "leo-the-pug[bot]"}}]`)
	f.REST("GET", "/repos/pug-sh/app/issues", 200, `[{"number": 9, "state": "open", "title": "Twemoji sync failed",
	  "user": {"login": "leo-the-pug[bot]"}, "body": "<!-- leo:twemoji-failed `+next+` -->"}]`)
	f.REST("GET", "/repos/pug-sh/app/compare/main...leo/twemoji", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	out, err := f.run(true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := strings.Join([]string{
		"app: main has v18.0.0's pictures",
		`dry-run: app#9: comment "The sync worked at Twemoji [v18.0.0](` + releaseURL("v18.0.0") + `), so I'm closing this."`,
		"dry-run: app#9: close",
		`dry-run: app#7: comment "main has these pictures now, so I'm closing this."`,
		"dry-run: app#7: close",
		"dry-run: app: delete branch leo/twemoji",
	}, "\n")
	if out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
}

const openPR = `[{"number": 7, "title": "Sync Twemoji to v18.0.0", "user": {"login": "leo-the-pug[bot]"}}]`

// The server answers for no download, since a branch that has the pictures needs none.
func TestRunLeavesABranchThatHasThesePictures(t *testing.T) {
	for _, tt := range []struct {
		name, open, closed, want string
	}{
		{"its pull request is open", openPR, "", "app: leo/twemoji already has v18.0.0's pictures"},
		{"someone closed its pull request", "[]", `[{"number": 6, "head": {"sha": "` + branchTip + `"}}]`,
			"app: someone closed #6 at 1e0a0000, so I've left it closed\napp: leo/twemoji already has v18.0.0's pictures"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, holding(svgs17(), noticeOf("v17.0.3", old)))
			f.release("v18.0.0", next, svgs18())
			f.REST("GET", "/repos/pug-sh/app/pulls", 200, tt.open)
			if tt.closed != "" {
				f.REST("GET", "/repos/pug-sh/app/pulls?state=closed", 200, tt.closed)
			}
			f.REST("GET", "/repos/pug-sh/app/git/ref/heads/leo/twemoji", 200, `{"object": {"sha": "`+branchTip+`"}}`)
			f.app(branchTip, holding(svgs18(), noticeOf("v18.0.0", next)))
			out, err := f.run(true)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if out != tt.want {
				t.Errorf("output:\n%s\nwant:\n%s", out, tt.want)
			}
		})
	}
}

func TestRunMovesItsBranch(t *testing.T) {
	for _, tt := range []struct {
		name, open string
		on         held
		want       string
	}{
		{"to a newer release", openPR, holding(svgs17(), noticeOf("v17.0.3", old)), `dry-run: app#7: update to "Sync Twemoji to v18.0.0"`},
		// A run that moved the branch, then failed to open the pull request, leaves none.
		{"that has no pull request", "[]", holding(svgs18(), noticeOf("v18.0.0", next)), `dry-run: app: open pull request "Sync Twemoji to v18.0.0" from leo/twemoji`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, holding(svgs17(), noticeOf("v17.0.3", old)))
			f.release("v18.0.0", next, svgs18())
			f.blobs(svgs18(), changed18...)
			f.REST("GET", "/repos/pug-sh/app/pulls", 200, tt.open)
			f.REST("GET", "/repos/pug-sh/app/pulls?state=closed", 200, `[]`)
			f.REST("GET", "/repos/pug-sh/app/git/ref/heads/leo/twemoji", 200, `{"object": {"sha": "`+branchTip+`"}}`)
			f.app(branchTip, tt.on)
			f.REST("GET", "/repos/pug-sh/app/compare/main...leo/twemoji", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
			out, err := f.run(true)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			checkOutput(t, out, "dry-run: app: force leo/twemoji to the new commit", tt.want)
		})
	}
}

func TestRunLeavesSomeoneElsesBranch(t *testing.T) {
	f := newFake(t, holding(svgs17(), noticeOf("v17.0.3", old)))
	f.release("v18.0.0", next, svgs18())
	f.REST("GET", "/repos/pug-sh/app/pulls", 200, openPR)
	f.REST("GET", "/repos/pug-sh/app/git/ref/heads/leo/twemoji", 200, `{"object": {"sha": "`+branchTip+`"}}`)
	f.app(branchTip, holding(svgs17(), noticeOf("v17.0.3", old)))
	f.REST("GET", "/repos/pug-sh/app/compare/main...leo/twemoji", 200, `{"commits": [
	  {"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}, {"sha": "c2", "author": {"login": "poluruprvn"}}]}`)
	f.REST("GET", "/repos/pug-sh/app/issues/7/comments", 200, `[]`)
	out, err := f.run(true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	checkOutput(t, out, `dry-run: app#7: comment "This branch doesn't have what Twemoji [v18.0.0](`+releaseURL("v18.0.0")+`) needs, `+
		`but it has commits from someone else, so I've left it alone. Close this and delete the branch, and I'll open a fresh one."`,
		"    | <!-- leo:twemoji-locked "+next+" -->")
	if strings.Contains(out, "write ") {
		t.Errorf("wrote to someone else's branch:\n%s", out)
	}

	// The comment goes once for each release.
	f.REST("GET", "/repos/pug-sh/app/issues/7/comments", 200, `[{"user": {"login": "leo-the-pug[bot]"}, "body": "<!-- leo:twemoji-locked `+next+` -->"}]`)
	if out, err := f.run(true); err != nil || strings.Contains(out, "comment") {
		t.Errorf("the second run: %v\n%s", err, out)
	}

	// Without a pull request to comment on, only deleting the branch lets the sync go on.
	f.REST("GET", "/repos/pug-sh/app/pulls", 200, `[]`)
	out, err = f.run(true)
	if err == nil || !strings.Contains(err.Error(), "leo/twemoji has commits from someone else and no open pull request: delete the branch to resume syncing") {
		t.Errorf("Run = %v", err)
	}
	checkOutput(t, out, `dry-run: app: open issue "Twemoji sync failed"`)
}

func TestRunRefusesARelease(t *testing.T) {
	for _, tt := range []struct {
		name        string
		tag, commit string
		edit        func(svgs map[string]string)
		notice      string
		want        string
	}{
		{"a tag that moved", "v17.0.3", next, nil, "", "v17.0.3 is now 18a00000, not b6b55fef, which public/twemoji/NOTICE.md names"},
		{"a tag that moved, with the same pictures", "v17.0.3", next, func(svgs map[string]string) {
			clear(svgs)
			maps.Copy(svgs, svgs17())
		}, "", "v17.0.3 is now 18a00000, not b6b55fef, which public/twemoji/NOTICE.md names"},
		{"too few pictures", "v18.0.0", next, func(svgs map[string]string) { without(svgs, 100) }, "", "it has 3906 pictures, fewer than 4000"},
		{"a name the app can't find", "v18.0.0", next, func(svgs map[string]string) { svgs["rocket.svg"] = svg("M1 1h1") }, "", "rocket.svg isn't named by code points"},
		{"a picture that runs a script", "v18.0.0", next, func(svgs map[string]string) {
			svgs["1f680.svg"] = `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
		}, "", "pictures that do more than draw: 1, such as 1f680.svg: it has a <script> element"},
		{"a notice without its release", "v18.0.0", next, nil, "# Twemoji\n", "public/twemoji/NOTICE.md doesn't name one release and commit"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := holding(svgs17(), noticeOf("v17.0.3", old))
			if tt.notice != "" {
				h.notice = tt.notice
			}
			f := newFake(t, h)
			svgs := svgs18()
			if tt.edit != nil {
				tt.edit(svgs)
			}
			f.release(tt.tag, tt.commit, svgs)
			f.blobs(svgs, changed18...)
			out, err := f.run(true)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Run = %v, want %q", err, tt.want)
			}
			checkOutput(t, out, `dry-run: app: open issue "Twemoji sync failed"`,
				"    | Syncing the app's emoji pictures to Twemoji ["+tt.tag+"]("+releaseURL(tt.tag)+") failed. [The run]("+failedRun+") has the whole log.",
				tt.want)
			if failureMarker.FindString(out) == "" {
				t.Errorf("no marker:\n%s", out)
			}
			if strings.Contains(out, "write ") {
				t.Errorf("wrote a refused release:\n%s", out)
			}
		})
	}
}

func TestRunReportsNoRelease(t *testing.T) {
	f := newFake(t, held{})
	f.REST("GET", "/repos/jdecked/twemoji/releases", 200, `[]`)
	out, err := f.run(true)
	if err == nil || !strings.Contains(err.Error(), "jdecked/twemoji has no release") {
		t.Errorf("Run = %v", err)
	}
	checkOutput(t, out, "    | I couldn't find Twemoji's newest release. [The run]("+failedRun+") has the whole log.")
}

var failureMarker = regexp.MustCompile(`<!-- leo:twemoji-failed [0-9a-f]{16} -->`)

// Closing the failure issue holds for that failure alone, not for the next one of the same release.
func TestRunLeavesAFailureSomeoneClosed(t *testing.T) {
	run := func(notice string, svgs map[string]string, issues string) string {
		f := newFake(t, holding(svgs17(), notice))
		f.release("v18.0.0", next, svgs)
		f.REST("GET", "/repos/pug-sh/app/issues", 200, issues)
		f.REST("GET", "/repos/pug-sh/app/issues/9", 200, `{"number": 9, "state": "closed", "closed_by": {"login": "poluruprvn"}}`)
		out, err := f.run(true)
		if err == nil {
			t.Errorf("Run = nil\n%s", out)
		}
		return out
	}
	marker := failureMarker.FindString(run("# Twemoji\n", svgs18(), `[]`))
	closed := `[{"number": 9, "state": "closed", "user": {"login": "leo-the-pug[bot]"}, "body": "` + marker + `"}]`
	if out := run("# Twemoji\n", svgs18(), closed); !strings.Contains(out, "app: someone closed #9") || strings.Contains(out, "open issue") {
		t.Errorf("the same failure again:\n%s", out)
	}
	if out := run(noticeOf("v17.0.3", old), without(svgs18(), 100), closed); !strings.Contains(out, `dry-run: app: open issue "Twemoji sync failed"`) {
		t.Errorf("another failure:\n%s", out)
	}
}

// without drops n of the pictures that only fill a release.
func without(svgs map[string]string, n int) map[string]string {
	for i := range n {
		delete(svgs, fmt.Sprintf("%x.svg", 0x20000+i))
	}
	return svgs
}

// The app may move its pictures or their list, and Leo mustn't write a second copy where they were.
func TestRunReportsWhatTheAppLacks(t *testing.T) {
	for _, tt := range []struct {
		name string
		lose func(f fake)
		want string
	}{
		{"its pictures", func(f fake) { f.REST("GET", "/repos/pug-sh/app/git/trees/root-"+tip, 200, `{"tree": []}`) }, "app has no public/twemoji in tree root-45e"},
		{"their list", func(f fake) {
			f.REST("GET", "/repos/pug-sh/app/contents/"+listPath+"?ref="+tip, 404, `{"message": "Not Found"}`)
		}, "app has no src/lib/twemoji-manifest.txt at 45edb510"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t, holding(svgs17(), noticeOf("v17.0.3", old)))
			f.release("v18.0.0", next, svgs18())
			tt.lose(f)
			out, err := f.run(true)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Run = %v, want %q", err, tt.want)
			}
			checkOutput(t, out, `dry-run: app: open issue "Twemoji sync failed"`)
		})
	}
}

// GitHub lists the newest release first, which can be a fix for an older version.
func TestRunTakesTheHighestRelease(t *testing.T) {
	f := newFake(t, holding(svgs17(), noticeOf("v17.0.3", old)))
	f.release("v17.0.3", old, svgs17(),
		object{"tag_name": "v16.0.2", "html_url": releaseURL("v16.0.2")},
		object{"tag_name": "v9.0.0", "html_url": releaseURL("v9.0.0")},
		object{"tag_name": "v18.0.0-rc.1", "prerelease": true, "html_url": releaseURL("v18.0.0-rc.1")},
		// The notice can't name it, so the next run couldn't read it back.
		object{"tag_name": "v18.0.0-rc.2", "html_url": releaseURL("v18.0.0-rc.2")})
	if out, err := f.run(true); err != nil || out != "app: main has v17.0.3's pictures" {
		t.Errorf("%v\n%s", err, out)
	}
}

// GitHub takes 65,536 characters, and a redraw of every picture needs more.
func TestPRBodyFitsInAPullRequest(t *testing.T) {
	d := diff{}
	want := map[string]picture{}
	for i := range 4010 {
		p := fmt.Sprintf("1f3f4-e0067-e0062-e0065-%x.svg", 0xe0000+i)
		want[p] = picture{File: p}
		switch i % 3 {
		case 0:
			d.added = append(d.added, p)
		case 1:
			d.changed = append(d.changed, p)
		default:
			d.removed = append(d.removed, p)
		}
	}
	body := prBody(target{Release: gh.Release{Tag: "v18.0.0", URL: releaseURL("v18.0.0")}, Commit: next}, tip, d, want)
	if len(body) > 65_536 {
		t.Errorf("the body is %d characters", len(body))
	}
	for _, w := range []string{"**New: 1337**", "**Changed: 1337**", "**Removed: 1336**", " more"} {
		if !strings.Contains(body, w) {
			t.Errorf("body lacks %q", w)
		}
	}
	if !strings.HasSuffix(body, "I'll update this branch when Twemoji's pictures change again.") {
		t.Errorf("body ends with %q", path.Base(body[len(body)-80:]))
	}
}
