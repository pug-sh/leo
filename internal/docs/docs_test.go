package docs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

const (
	tip      = "1111111111111111111111111111111111111111"
	android  = "src/content/docs/sdks/android.mdx"
	props    = "src/content/docs/reference/auto-properties.mdx"
	released = "https://github.com/pug-sh/sdk-android/releases/tag/v0.3.1"
)

var cfg = mustParse(`repos:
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
`)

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

// docsAt answers the reads of the docs' main: its default branch, its tip, the latest releases,
// and the pinned files with android and props as their content.
func docsAt(s *ghtest.Server, androidRelease, androidContent, propsContent string) {
	s.REST("GET", "/repos/pug-sh/docs", 200, `{"default_branch": "main"}`)
	s.REST("GET", "/repos/pug-sh/docs/git/ref/heads/main", 200, `{"object": {"sha": "`+tip+`"}}`)
	s.REST("GET", "/repos/pug-sh/sdk-android/releases/latest", 200, `{"tag_name": "`+androidRelease+`", "html_url": "`+released+`"}`)
	s.REST("GET", "/repos/pug-sh/sdk-react-native/releases/latest", 404, `{"message": "Not Found"}`)
	s.REST("GET", "/repos/pug-sh/docs/contents/"+android+"?ref="+tip, 200, file(androidContent))
	s.REST("GET", "/repos/pug-sh/docs/contents/"+props+"?ref="+tip, 200, file(propsContent))
}

func run(t *testing.T, s *ghtest.Server) string {
	t.Helper()
	c, out := s.Client(true)
	if err := Run(context.Background(), c, cfg, ""); err != nil {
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
