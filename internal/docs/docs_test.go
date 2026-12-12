package docs

import (
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pug-sh/leo/internal/compat"
	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

const (
	tip      = "1111111111111111111111111111111111111111"
	android  = "src/content/docs/sdks/android.mdx"
	props    = "src/content/docs/reference/auto-properties.mdx"
	released = "https://github.com/pug-sh/sdk-android/releases/tag/v0.3.1"
	dataPath = "src/data/compatibility.json"
	notFound = `{"message": "Not Found"}`
	// protocol is the protocol.json that every SDK release in these tests carries.
	protocol = `{"format":1}`
	// compatIssue is Leo's open issue about a collection that failed in an earlier run.
	compatIssue = `[{"number": 3, "state": "open", "title": "Compatibility data collection failed", "user": {"login": "leo-the-pug[bot]"},
	  "body": "An earlier failure.\n\n<!-- leo:compat-failed 0000000000000000 -->"}]`
)

const pins = `repos:
  sdk-android:
    docs:
      - file: ` + android + `
        pin: implementation("sh.pug:android:{version}")
      - file: ` + props + `
        pin: "| Android SDK version | ` + "`{version}`" + ` |"
  sdk-react-native:
    docs:
      - file: ` + props + `
        pin: "| React Native SDK version | ` + "`{version}`" + ` |"
`

var (
	cfg = mustParse(pins)
	// dataCfg collects the compatibility data of one SDK, sdk-go, whose tags are its releases. It
	// pins nothing.
	dataCfg = mustParse("compatibility:\n  file: " + dataPath + "\nrepos:\n  sdk-go:\n    registry: tags\n")
	// pinsAndDataCfg has the pins, and collects the data of sdk-browser, which npm publishes.
	pinsAndDataCfg = mustParse("compatibility:\n  file: " + dataPath + "\n" + pins + "  sdk-browser:\n    registry: npm:@pug-sh/browser\n")
	// tagTime is when each tag in these tests was made.
	tagTime = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
)

func init() {
	// A collection that fails is tried again at once in these tests.
	collectAgainAfter = 0
}

func mustParse(yaml string) *config.Config {
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		panic(err)
	}
	return cfg
}

func androidPage(version string) string {
	return "```kotlin\ndependencies {\n    implementation(\"sh.pug:android:" + version + "\")\n}\n```\n\nSince 0.2.0, durations go out as numbers.\n"
}

func propsPage(android, reactNative string) string {
	return "| `$sdkVersion` | string | Android SDK version | `" + android + "` |\n" +
		"| `$sdkVersion` | string | React Native SDK version | `" + reactNative + "` |\n"
}

func file(content string) string {
	b, _ := json.Marshal(map[string]string{"type": "file", "encoding": "base64", "sha": "blob", "content": base64.StdEncoding.EncodeToString([]byte(content))})
	return string(b)
}

// docsMain answers the reads of the docs' main: its default branch and its tip.
func docsMain(s *ghtest.Server) {
	s.REST("GET", "/repos/pug-sh/docs", 200, `{"default_branch": "main"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/main", 200, `{"object": {"sha": "`+tip+`"}}`)
}

// docsAt answers the reads of the docs' main: its default branch, its tip, the latest releases,
// and the pinned files with android and props as their content.
func docsAt(s *ghtest.Server, androidRelease, androidContent, propsContent string) {
	docsMain(s)
	s.REST("GET", "/repos/pug-sh/sdk-android/releases/latest", 200, `{"tag_name": "`+androidRelease+`", "html_url": "`+released+`"}`)
	s.REST("GET", "/repos/pug-sh/sdk-react-native/releases/latest", 404, `{"message": "Not Found"}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+android+"?ref="+tip, 200, file(androidContent))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+props+"?ref="+tip, 200, file(propsContent))
}

// dataAt has the docs serve data as the data file at ref, or no data file for nil.
func dataAt(s *ghtest.Server, ref string, data []byte) {
	if data == nil {
		s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref="+ref, 404, notFound)
		return
	}
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref="+ref, 200, file(string(data)))
}

// dataOf is the data file that Leo writes for these releases of repo, each tagged at tagTime,
// published, and carrying protocol.
func dataOf(t *testing.T, repo string, versions ...string) []byte {
	t.Helper()
	d := &compat.Data{Format: compat.Format, SDKs: map[string][]compat.Release{}}
	for _, v := range versions {
		d.SDKs[repo] = append(d.SDKs[repo], compat.Release{Version: v, Time: tagTime, Tagged: true, Published: true, Protocol: jsontext.Value(protocol)})
	}
	data, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// sdk answers what every collection reads: pug's tags, none yet, the org's repos, with repo the
// one SDK, and repo's tags. The rest of a tag is read only while the data doesn't have it.
func sdk(s *ghtest.Server, repo string, tags ...string) {
	tagsOf(s, "pug")
	s.REST("GET", "/orgs/pug-sh/repos", 200, `[{"name": "pug", "visibility": "public", "topics": ["go"]}, {"name": "`+repo+`", "visibility": "public", "topics": ["pug-sdk"]}]`)
	tagsOf(s, repo, tags...)
}

// sdkGo is sdk for sdk-go, and answers that its newest tag has no go.mod: every collection reads
// an SDK's newest go.mod, for its retractions.
func sdkGo(s *ghtest.Server, tags ...string) {
	sdk(s, "sdk-go", tags...)
	s.REST("GET", "/repos/pug-sh/sdk-go/contents/go.mod?ref="+tags[len(tags)-1], 404, notFound)
}

func tagsOf(s *ghtest.Server, repo string, names ...string) {
	nodes := make([]string, len(names))
	for i, name := range names {
		nodes[i] = fmt.Sprintf(`{"name": %q, "target": {"__typename": "Commit", "oid": %q, "committedDate": %q}}`, name, tip, tagTime.Format(time.RFC3339))
	}
	s.GraphQL("refs(refPrefix", map[string]string{"name": repo},
		`{"repository": {"refs": {"nodes": [`+strings.Join(nodes, ", ")+`], "pageInfo": {"hasNextPage": false, "endCursor": "end"}}}}`)
}

// failingRegistries are package registries that answer every request with a 403, a fault that
// doesn't pass, so no request waits to be sent again.
func failingRegistries(t *testing.T) compat.Endpoints {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The body is quoted in the issue, where Leo would trust a marker.
		http.Error(w, "denied <!-- leo:compat-failed injected -->", http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	return compat.Endpoints{NPM: srv.URL, RubyGems: srv.URL, Pub: srv.URL, Maven: srv.URL, GHCR: srv.URL, BSR: srv.URL}
}

func run(t *testing.T, s *ghtest.Server) string {
	t.Helper()
	return runWith(t, s, cfg, compat.Endpoints{})
}

func runWith(t *testing.T, s *ghtest.Server, cfg *config.Config, ep compat.Endpoints) string {
	t.Helper()
	c, out := s.Client(true)
	if err := Run(context.Background(), c, cfg, ep, ""); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return out.String()
}

func checkOutput(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func checkNotInOutput(t *testing.T, out string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(out, u) {
			t.Errorf("output has %q:\n%s", u, out)
		}
	}
}

func TestRunOpensPullRequest(t *testing.T) {
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.2.1", "0.1.0"))
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 404, `{"message": "Not Found"}`)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	checkOutput(t, run(t, s),
		"sdk-react-native: no release yet",
		"dry-run: docs: write 2 changed files on top of tree maintree",
		`dry-run: docs: commit "Bump SDK versions in the docs" on top of 11111111`,
		"dry-run: docs: create branch leo/sdk-versions at the new commit",
		`dry-run: docs: open pull request "Bump SDK versions in the docs" from leo/sdk-versions`,
		"    | - sdk-android [0.3.1]("+released+"), from 0.2.1, 0.3.0: `"+android+"`, `"+props+"`\n",
		"    | The changelog and upgrade notes on each SDK's page are still yours to write.",
	)
}

func TestApply(t *testing.T) {
	latest := map[string]gh.Release{"sdk-android": {Tag: "v0.3.1", URL: released}}
	files := map[string][]byte{android: []byte(androidPage("0.3.0")), props: []byte(propsPage("0.4.0-rc.1", "0.1.0"))}
	next, bumps, missing := apply(cfg, pinned(cfg), latest, files)
	if got, want := string(next[android]), androidPage("0.3.1"); got != want {
		t.Errorf("android page:\n%s\nwant:\n%s", got, want)
	}
	if _, ok := next[props]; ok {
		t.Error("moved a newer version back")
	}
	if len(bumps) != 1 || bumps[0].Version != "0.3.1" || len(bumps[0].Files) != 1 || len(missing) != 0 {
		t.Errorf("bumps = %+v, missing = %v", bumps, missing)
	}
}

func TestRunSettlesOnceMainHasTheVersions(t *testing.T) {
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.1"), propsPage("0.3.1", "0.1.0"))
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Bump SDK versions in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	checkOutput(t, run(t, s),
		"docs: main names every SDK's latest release",
		`dry-run: docs#7: comment "main names these versions now, so I'm closing this."`,
		"dry-run: docs#7: close",
		"dry-run: docs: delete branch leo/sdk-versions",
	)
}

func TestRunReportsAMissingPin(t *testing.T) {
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", "Install it from Maven Central.\n", propsPage("0.3.1", "0.1.0"))
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[]`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	checkOutput(t, run(t, s),
		`dry-run: leo: open issue "Docs version bump failed"`,
		"    | - sdk-android: `"+android+"` doesn't have `implementation(\"sh.pug:android:{version}\")`\n",
		"    | Fix the pin in leo.yaml, or put the text back in the docs.",
	)
}

func TestRunLeavesABranchThatHasTheseVersions(t *testing.T) {
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.3.1", "0.1.0"))
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Bump SDK versions in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+android+"?ref=branchtip", 200, file(androidPage("0.3.1")))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+props+"?ref=branchtip", 200, file(propsPage("0.3.1", "0.1.0")))
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	if got, want := strings.TrimSpace(run(t, s)), "sdk-react-native: no release yet\ndocs: leo/sdk-versions already has these versions"; got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
}

func TestRunLeavesSomeoneElsesBranch(t *testing.T) {
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.3.1", "0.1.0"))
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Bump SDK versions in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+props+"?ref=branchtip", 200, file(propsPage("0.3.1", "0.1.0")))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+android+"?ref=branchtip", 200, file(androidPage("0.3.0")))
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "poluruprvn"}}]}`)
	s.REST("GET", "/repos/pug-sh/docs/issues/7/comments", 200, `[]`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	checkOutput(t, run(t, s),
		`dry-run: docs#7: comment "The docs now need sdk-android 0.3.1, but this branch has commits from someone else, so I've left it alone.`,
	)
}

func TestInline(t *testing.T) {
	for in, want := range map[string]string{
		"pug_flutter: ^{version}":    "`pug_flutter: ^{version}`",
		"| iOS | `{version}` |":      "``| iOS | `{version}` |``",
		"`{version}`":                "`` `{version}` ``",
		"(`/v{version}/`) and ``x``": "``` (`/v{version}/`) and ``x`` ```",
	} {
		if got := inline(in); got != want {
			t.Errorf("inline(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRunAddsCompatibilityData(t *testing.T) {
	s := ghtest.New(t)
	docsMain(s)
	dataAt(s, tip, nil)
	dataAt(s, "leo/sdk-versions", nil)
	sdkGo(s, "v0.0.1")
	s.REST("GET", "/repos/pug-sh/sdk-go/contents/protocol.json?ref=v0.0.1", 200, file(protocol))
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 404, notFound)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, dataCfg, compat.Endpoints{})
	checkOutput(t, out,
		"dry-run: docs: write 1 changed files on top of tree maintree",
		`dry-run: docs: commit "Update SDK compatibility data in the docs" on top of 11111111`,
		`dry-run: docs: open pull request "Update SDK compatibility data in the docs" from leo/sdk-versions`,
		"    | Updates `src/data/compatibility.json`, which the compatibility page reads:\n    | \n"+
			"    | - every pug tag (0) and SDK version (1), collected for the first time\n    | \n"+
			"    | I'll update this branch as new releases come out.\n",
	)
	checkNotInOutput(t, out, "Moves the versions", "changelog")
}

func TestRunCollectsFromLeosBranch(t *testing.T) {
	// No protocol.json is served: a tag already in the data isn't read again.
	s := ghtest.New(t)
	docsMain(s)
	data := dataOf(t, "sdk-go", "0.0.1")
	dataAt(s, tip, nil)
	dataAt(s, "leo/sdk-versions", data)
	sdkGo(s, "v0.0.1")
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Update SDK compatibility data in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	dataAt(s, "branchtip", data)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	if got, want := strings.TrimSpace(runWith(t, s, dataCfg, compat.Endpoints{})), "docs: leo/sdk-versions already has these changes"; got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
}

func TestRunUpdatesLeosBranch(t *testing.T) {
	// main has no data file yet, so only the branch's own copy shows that it lacks sdk-go 0.0.2.
	s := ghtest.New(t)
	docsMain(s)
	old := dataOf(t, "sdk-go", "0.0.1")
	dataAt(s, tip, nil)
	dataAt(s, "leo/sdk-versions", old)
	sdkGo(s, "v0.0.1", "v0.0.2")
	s.REST("GET", "/repos/pug-sh/sdk-go/contents/protocol.json?ref=v0.0.2", 200, file(protocol))
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Update SDK compatibility data in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	dataAt(s, "branchtip", old)
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	checkOutput(t, runWith(t, s, dataCfg, compat.Endpoints{}),
		"dry-run: docs: write 1 changed files on top of tree maintree",
		"dry-run: docs: force leo/sdk-versions to",
		`dry-run: docs#7: update to "Update SDK compatibility data in the docs"`,
		"    | - every pug tag (0) and SDK version (2), collected for the first time\n",
	)
}

func TestRunReplacesOlderDataOnLeosBranch(t *testing.T) {
	// main has sdk-go 0.0.2 and Leo's branch doesn't, so merging the branch would take it out.
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.3.1", "0.1.0"))
	older := dataOf(t, "sdk-go", "0.0.1")
	dataAt(s, tip, dataOf(t, "sdk-go", "0.0.1", "0.0.2"))
	dataAt(s, "leo/sdk-versions", older)
	sdkGo(s, "v0.0.1", "v0.0.2")
	s.REST("GET", "/repos/pug-sh/sdk-go/contents/protocol.json?ref=v0.0.2", 200, file(protocol))
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Bump SDK versions in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+props+"?ref=branchtip", 200, file(propsPage("0.3.1", "0.1.0")))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+android+"?ref=branchtip", 200, file(androidPage("0.3.1")))
	dataAt(s, "branchtip", older)
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	cfg := mustParse("compatibility:\n  file: " + dataPath + "\n" + pins + "  sdk-go:\n    registry: tags\n")
	out := runWith(t, s, cfg, compat.Endpoints{})
	checkOutput(t, out,
		"dry-run: docs: write 1 changed files on top of tree maintree",
		"dry-run: docs: force leo/sdk-versions to",
	)
	checkNotInOutput(t, out, "Updates `src/data/compatibility.json`")
}

func TestRunKeepsPinsWhenCollectionFails(t *testing.T) {
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.2.1", "0.1.0"))
	dataAt(s, tip, nil)
	dataAt(s, "leo/sdk-versions", nil)
	sdk(s, "sdk-browser", "v0.1.9")
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 404, notFound)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, pinsAndDataCfg, failingRegistries(t))
	checkOutput(t, out,
		"warning: docs: collecting the compatibility data failed, so I'll try once more: registry npm:@pug-sh/browser: GET ",
		"warning: docs: couldn't collect the compatibility data: registry npm:@pug-sh/browser: GET ",
		`dry-run: leo: open issue "Compatibility data collection failed"`,
		"    | I couldn't collect the SDK compatibility data for the docs:\n",
		"403 Forbidden",
		"    | The version bumps still go out, with the data the pull request had. If I can't read that data, "+
			"or can't read main's while no pull request is open, they go out without it, "+
			"and the next run that collects reads it again from the sources.\n",
		"dry-run: docs: write 2 changed files on top of tree maintree",
		`dry-run: docs: open pull request "Bump SDK versions in the docs" from leo/sdk-versions`,
		"    | - sdk-android [0.3.1]("+released+"), from 0.2.1, 0.3.0: `"+android+"`, `"+props+"`\n",
	)
	checkNotInOutput(t, out, "Updates `src/data/compatibility.json`")
	// The issue quotes the error with its marker broken, where Leo would trust it. The run's log
	// has it as it is.
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "    | ") && strings.Contains(line, "<!-- leo:compat-failed injected") {
			t.Errorf("the issue quotes the marker as it is: %s", line)
		}
	}
}

func TestRunKeepsTheBranchDataWhenCollectionFails(t *testing.T) {
	// The branch has sdk-browser 0.1.9, which main doesn't, from before sdk-android 0.3.1 came out.
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.3.1", "0.1.0"))
	newer := dataOf(t, "sdk-browser", "0.1.8", "0.1.9")
	dataAt(s, tip, dataOf(t, "sdk-browser", "0.1.8"))
	dataAt(s, "leo/sdk-versions", newer)
	sdk(s, "sdk-browser", "v0.1.8", "v0.1.9")
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Bump SDK versions in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+props+"?ref=branchtip", 200, file(propsPage("0.3.1", "0.1.0")))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+android+"?ref=branchtip", 200, file(androidPage("0.3.0")))
	dataAt(s, "branchtip", newer)
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, compatIssue)
	out := runWith(t, s, pinsAndDataCfg, failingRegistries(t))
	checkOutput(t, out,
		`dry-run: leo#3: update to "Compatibility data collection failed"`,
		"dry-run: docs: write 2 changed files on top of tree maintree",
		`dry-run: docs#7: update to "Bump SDK versions in the docs"`,
		"    | Updates `src/data/compatibility.json`, which the compatibility page reads:\n    | \n    | - sdk-browser 0.1.9\n",
	)
	checkNotInOutput(t, out, "dry-run: leo#3: close")
}

func TestRunCollectsAgainAfterAFailure(t *testing.T) {
	// npm refuses the first collection and serves the second: the pull request carries the data,
	// and no issue opens.
	s := ghtest.New(t)
	docsMain(s)
	dataAt(s, tip, nil)
	dataAt(s, "leo/sdk-versions", nil)
	sdk(s, "sdk-browser", "v0.1.9")
	s.REST("GET", "/repos/pug-sh/sdk-browser/contents/protocol.json?ref=v0.1.9", 200, file(protocol))
	s.REST("GET", "/repos/pug-sh/sdk-browser/contents/go.mod?ref=v0.1.9", 404, notFound)
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 404, notFound)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	var refused atomic.Bool
	npm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !refused.Swap(true) {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		io.WriteString(w, `{"versions": {"0.1.9": {}}, "time": {"0.1.9": "2026-12-01T10:05:00.000Z"}}`)
	}))
	t.Cleanup(npm.Close)
	browserCfg := mustParse("compatibility:\n  file: " + dataPath + "\nrepos:\n  sdk-browser:\n    registry: npm:@pug-sh/browser\n")

	out := runWith(t, s, browserCfg, compat.Endpoints{NPM: npm.URL})
	checkOutput(t, out,
		"warning: docs: collecting the compatibility data failed, so I'll try once more: registry npm:@pug-sh/browser: GET ",
		`dry-run: docs: open pull request "Update SDK compatibility data in the docs" from leo/sdk-versions`,
		"    | - every pug tag (0) and SDK version (1), collected for the first time\n",
	)
	checkNotInOutput(t, out, "couldn't collect", "Compatibility data collection failed")
}

func TestRunKeepsABranchCopyItCantRead(t *testing.T) {
	// A newer Leo wrote the copy on Leo's branch, which this one can't read, and main has an older
	// copy. Trying again can't help, so it doesn't, and the branch keeps its copy.
	s := ghtest.New(t)
	docsMain(s)
	newer := []byte(`{"format": 2}`)
	dataAt(s, tip, dataOf(t, "sdk-go", "0.0.1"))
	dataAt(s, "leo/sdk-versions", newer)
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Update SDK compatibility data in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	dataAt(s, "branchtip", newer)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, dataCfg, compat.Endpoints{})
	checkOutput(t, out,
		`dry-run: leo: open issue "Compatibility data collection failed"`,
		"    | src/data/compatibility.json on leo/sdk-versions: compatibility data has format 2, and this leo reads only format 1\n",
		"docs: leo/sdk-versions already has these changes",
	)
	checkNotInOutput(t, out, "try once more")
}

func TestRunKeepsPinsWhenTheDataPathIsADirectory(t *testing.T) {
	// leo.yaml names a directory of the docs: the collection fails, and the bumps still go out.
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.2.1", "0.1.0"))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref="+tip, 200, `[{"type": "file", "name": "a.json", "path": "`+dataPath+`/a.json", "sha": "a"}]`)
	dataAt(s, "leo/sdk-versions", nil)
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 404, notFound)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, pinsAndDataCfg, compat.Endpoints{})
	checkOutput(t, out,
		`dry-run: leo: open issue "Compatibility data collection failed"`,
		"src/data/compatibility.json at 11111111 is a directory",
		"dry-run: docs: write 2 changed files on top of tree maintree",
		`dry-run: docs: open pull request "Bump SDK versions in the docs" from leo/sdk-versions`,
	)
	checkNotInOutput(t, out, "Updates `src/data/compatibility.json`")
}

func TestRunKeepsTheBranchDataWhenMainsCantBeRead(t *testing.T) {
	// GitHub fails to serve main's copy, so its format can't be checked, and nothing shows what
	// the branch's copy changes: the open pull request keeps that copy as it is, and the bump goes
	// out beside it.
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.3.1", "0.1.0"))
	branch := dataOf(t, "sdk-browser", "0.1.8", "0.1.9")
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref="+tip, 500, `{"message": "Server Error"}`)
	dataAt(s, "leo/sdk-versions", branch)
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Bump SDK versions in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+props+"?ref=branchtip", 200, file(propsPage("0.3.1", "0.1.0")))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+android+"?ref=branchtip", 200, file(androidPage("0.3.0")))
	dataAt(s, "branchtip", branch)
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, pinsAndDataCfg, compat.Endpoints{})
	checkOutput(t, out,
		`dry-run: leo: open issue "Compatibility data collection failed"`,
		"500 Server Error",
		"dry-run: docs: write 2 changed files on top of tree maintree",
		`dry-run: docs#7: update to "Bump SDK versions in the docs"`,
		"    | Updates `src/data/compatibility.json`, which the compatibility page reads:\n    | \n    | - changes I can't list, since I can't read this data\n",
	)
}

// mergedBranch has the fake GitHub serve Leo's branch, at branchtip with data, as #7 left it when
// it was merged: no pull request from it is open.
func mergedBranch(s *ghtest.Server, data []byte) {
	s.REST("GET", "/repos/pug-sh/docs/pulls?state=open", 200, `[]`)
	s.REST("GET", "/repos/pug-sh/docs/pulls?state=closed", 200, `[{"number": 7, "head": {"sha": "branchtip"}, "merged_at": "2026-12-01T10:00:00Z"}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	dataAt(s, "branchtip", data)
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
}

func TestRunOpensNoPullRequestForDataItCantCompare(t *testing.T) {
	// GitHub fails to serve main's copy, and no pull request is open: #7 may have brought main
	// the branch's copy when it was merged, and nothing shows what that copy changes, so no pull
	// request opens to carry it.
	s := ghtest.New(t)
	docsMain(s)
	branch := dataOf(t, "sdk-go", "0.0.1")
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref="+tip, 500, `{"message": "Server Error"}`)
	dataAt(s, "leo/sdk-versions", branch)
	mergedBranch(s, branch)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, dataCfg, compat.Endpoints{})
	checkOutput(t, out,
		`dry-run: leo: open issue "Compatibility data collection failed"`,
		"docs: I can't read main's copy of the data, so I've left leo/sdk-versions's out of a new pull request",
	)
	checkNotInOutput(t, out, "dry-run: docs", "needs no changes")
}

func TestRunOpensABumpWithoutDataItCantCompare(t *testing.T) {
	// The same, with sdk-android 0.3.1 due: the bump goes out in a new pull request, without the
	// branch's copy of the data.
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.3.1", "0.1.0"))
	branch := dataOf(t, "sdk-browser", "0.1.8")
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref="+tip, 500, `{"message": "Server Error"}`)
	dataAt(s, "leo/sdk-versions", branch)
	mergedBranch(s, branch)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+props+"?ref=branchtip", 200, file(propsPage("0.3.1", "0.1.0")))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+android+"?ref=branchtip", 200, file(androidPage("0.3.0")))
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, pinsAndDataCfg, compat.Endpoints{})
	checkOutput(t, out,
		"docs: I can't read main's copy of the data, so I've left leo/sdk-versions's out of a new pull request",
		"dry-run: docs: write 1 changed files on top of tree maintree",
		`dry-run: docs: open pull request "Bump SDK versions in the docs" from leo/sdk-versions`,
	)
	checkNotInOutput(t, out, "Updates `src/data/compatibility.json`")
}

func TestRunSendsBumpsWithoutDataItCantRead(t *testing.T) {
	// GitHub serves neither copy of the data while sdk-android 0.3.1 is due: the bump goes out on
	// top of main, without the data on Leo's branch, which a run that collects reads again.
	s := ghtest.New(t)
	docsAt(s, "v0.3.1", androidPage("0.3.0"), propsPage("0.2.1", "0.1.0"))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref="+tip, 500, `{"message": "Server Error"}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref=leo/sdk-versions", 500, `{"message": "Server Error"}`)
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Update SDK compatibility data in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+props+"?ref=branchtip", 200, file(propsPage("0.2.1", "0.1.0")))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+android+"?ref=branchtip", 200, file(androidPage("0.3.0")))
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, pinsAndDataCfg, compat.Endpoints{})
	checkOutput(t, out,
		`dry-run: leo: open issue "Compatibility data collection failed"`,
		"they go out without it, and the next run that collects reads it again from the sources.\n",
		"dry-run: docs: write 2 changed files on top of tree maintree",
		`dry-run: docs: commit "Bump SDK versions in the docs" on top of 11111111`,
		"dry-run: docs: force leo/sdk-versions to",
		`dry-run: docs#7: update to "Bump SDK versions in the docs"`,
	)
	checkNotInOutput(t, out, "Updates `src/data/compatibility.json`")
}

func TestRunCollectsOnMainWhenLeosBranchCantBeRead(t *testing.T) {
	// GitHub fails to serve the branch's copy, so the data is collected on top of main's, which
	// reads again from the sources what the branch's copy had: nothing fails.
	s := ghtest.New(t)
	docsMain(s)
	old := dataOf(t, "sdk-go", "0.0.1")
	dataAt(s, tip, old)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref=leo/sdk-versions", 500, `{"message": "Server Error"}`)
	sdkGo(s, "v0.0.1", "v0.0.2")
	s.REST("GET", "/repos/pug-sh/sdk-go/contents/protocol.json?ref=v0.0.2", 200, file(protocol))
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Update SDK compatibility data in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/leo/sdk-versions", 200, `{"object": {"sha": "branchtip"}}`)
	dataAt(s, "branchtip", old)
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/docs/compare/"+tip+"...main", 200, `{"status": "identical"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/commits/"+tip, 200, `{"sha": "`+tip+`", "tree": {"sha": "maintree"}}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, dataCfg, compat.Endpoints{})
	checkOutput(t, out,
		"docs: collecting on main's copy, since I can't read leo/sdk-versions's:",
		"dry-run: docs: force leo/sdk-versions to",
		`dry-run: docs#7: update to "Update SDK compatibility data in the docs"`,
		"    | - sdk-go 0.0.2\n",
	)
	checkNotInOutput(t, out, "Compatibility data collection failed")
}

func TestRunLeavesThePullRequestWhenNoCopyCanBeRead(t *testing.T) {
	// GitHub serves neither copy, so nothing tells whether main has the data that #7 carries: it
	// stays open.
	s := ghtest.New(t)
	docsMain(s)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref="+tip, 500, `{"message": "Server Error"}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+dataPath+"?ref=leo/sdk-versions", 500, `{"message": "Server Error"}`)
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Update SDK compatibility data in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
	out := runWith(t, s, dataCfg, compat.Endpoints{})
	checkOutput(t, out,
		`dry-run: leo: open issue "Compatibility data collection failed"`,
		"read src/data/compatibility.json at 11111111",
		"read src/data/compatibility.json at leo/sdk-",
		"docs: I've left leo/sdk-versions as it is, since I can't tell which data it has",
	)
	checkNotInOutput(t, out, "dry-run: docs#7: close", "collecting on main's copy")
}

func TestRunSettlesWhenMainHasTheData(t *testing.T) {
	// A run that collects also closes the issue about an earlier one that failed.
	s := ghtest.New(t)
	docsMain(s)
	dataAt(s, tip, dataOf(t, "sdk-go", "0.0.1"))
	dataAt(s, "leo/sdk-versions", nil)
	sdkGo(s, "v0.0.1")
	s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[{"number": 7, "title": "Update SDK compatibility data in the docs", "user": {"login": "leo-the-pug[bot]"}}]`)
	s.REST("GET", "/repos/pug-sh/docs/compare/main...leo/sdk-versions", 200, `{"commits": [{"sha": "c1", "author": {"login": "leo-the-pug[bot]"}}]}`)
	s.REST("GET", "/repos/pug-sh/leo/issues", 200, compatIssue)
	checkOutput(t, runWith(t, s, dataCfg, compat.Endpoints{}),
		`dry-run: docs#7: comment "main has these changes now, so I'm closing this."`,
		"dry-run: docs#7: close",
		"dry-run: docs: delete branch leo/sdk-versions",
		`dry-run: leo#3: comment "The last run collected the compatibility data, so I'm closing this."`,
		"dry-run: leo#3: close",
	)
}

func TestRunRefusesDataInANewerFormat(t *testing.T) {
	// A newer Leo wrote main's copy, which this one can't read, so it collects nothing and writes
	// nothing over it, even when Leo's branch has an older copy that it could collect on. That
	// holds when the newer format gives servers another shape too.
	for _, main := range []string{`{"format": 2}`, `{"format": 2, "servers": {"0.0.65": {}}}`} {
		for _, branch := range [][]byte{nil, dataOf(t, "sdk-go", "0.0.1")} {
			s := ghtest.New(t)
			docsMain(s)
			dataAt(s, tip, []byte(main))
			dataAt(s, "leo/sdk-versions", branch)
			sdkGo(s, "v0.0.1")
			s.REST("GET", "/repos/pug-sh/docs/pulls", 200, `[]`)
			s.REST("GET", "/repos/pug-sh/leo/issues", 200, `[]`)
			out := runWith(t, s, dataCfg, compat.Endpoints{})
			checkOutput(t, out,
				`dry-run: leo: open issue "Compatibility data collection failed"`,
				"    | src/data/compatibility.json on main: compatibility data has format 2, and this leo reads only format 1\n",
			)
			checkNotInOutput(t, out, "dry-run: docs")
		}
	}
}

func TestTextsCarryBumpsAndData(t *testing.T) {
	bumps := []Bump{{Repo: "sdk-android", Release: gh.Release{Tag: "v0.3.1", URL: released}, Version: "0.3.1", From: []string{"0.3.0"}, Files: []string{android}}}
	data := &dataFile{path: dataPath, next: []byte("{}\n"), changes: []string{"pug v0.0.70", "sdk-go 0.1.0"}}
	if got, want := commitMessage(bumps, data), "Bump SDK versions in the docs\n\nTo sdk-android 0.3.1.\n\npug v0.0.70\nsdk-go 0.1.0\n"; got != want {
		t.Errorf("commitMessage =\n%q\nwant\n%q", got, want)
	}
	if got, want := commitMessage(nil, data), "Update SDK compatibility data in the docs\n\npug v0.0.70\nsdk-go 0.1.0\n"; got != want {
		t.Errorf("commitMessage without bumps =\n%q\nwant\n%q", got, want)
	}
	if got, want := prBody(bumps, data), "Moves the versions in the docs' install snippets and examples to each SDK's latest release.\n\n"+
		"- sdk-android [0.3.1]("+released+"), from 0.3.0: `"+android+"`\n\n"+
		"Updates `src/data/compatibility.json`, which the compatibility page reads:\n\n- pug v0.0.70\n- sdk-go 0.1.0\n\n"+
		"The changelog and upgrade notes on each SDK's page are still yours to write. I'll update this branch as new releases come out."; got != want {
		t.Errorf("prBody =\n%s\nwant\n%s", got, want)
	}
	if got, want := lockedComment(bumps, data), "The docs now need sdk-android 0.3.1, and these changes to `src/data/compatibility.json`, "+
		"but this branch has commits from someone else, so I've left it alone. Close this and delete the branch, and I'll open a fresh one.\n\n"+
		"- pug v0.0.70\n- sdk-go 0.1.0"; got != want {
		t.Errorf("lockedComment =\n%s\nwant\n%s", got, want)
	}
}

func TestDescribe(t *testing.T) {
	old := dataOf(t, "sdk-go", "0.0.1")
	for _, c := range []struct {
		name      string
		main, now []byte
		want      []string
	}{
		{"a new release", old, dataOf(t, "sdk-go", "0.0.1", "0.0.2"), []string{"sdk-go 0.0.2"}},
		{"written another way", old, []byte(strings.ReplaceAll(string(old), "  ", "\t")), []string{"no release changed, only how the file is written"}},
		// No line names a time that moved: this one mustn't pass for the file written another way.
		{"a change no line names", old, []byte(strings.Replace(string(old), "2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z", 1)), []string{"changes that only the diff shows"}},
		{"a format this leo can't read", []byte(`{"format": 2}`), old, []string{"changes I can't list, since I can't read this data"}},
	} {
		if got := describe(c.main, c.now); !slices.Equal(got, c.want) {
			t.Errorf("describe, %s = %q, want %q", c.name, got, c.want)
		}
	}
}
