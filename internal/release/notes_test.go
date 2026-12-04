package release

import (
	"strings"
	"testing"
)

func pr(n int, title string) Commit {
	return Commit{SHA: strings.Repeat("a", 40), PR: n, Title: title}
}

func TestClassify(t *testing.T) {
	for _, tt := range []struct {
		title string
		kind  kind
		text  string
	}{
		{"feat(profiles): sort by any property", feature, "sort by any property"},
		{"fix: drop a NUL in an external ID", fix, "drop a NUL in an external ID"},
		{"feat!: send durations as numbers", breaking, "send durations as numbers"},
		{"fix(api)!: refuse a reserved prefix", breaking, "refuse a reserved prefix"},
		{"chore(deps): bump the go-minor-patch group with 4 updates", dependency, "bump the go-minor-patch group with 4 updates"},
		{"build(deps-dev): bump vitest from 5.0.5 to 5.1.0", dependency, "bump vitest from 5.0.5 to 5.1.0"},
		{"Bump the bun-minor-patch group with 4 updates", dependency, "Bump the bun-minor-patch group with 4 updates"},
		{"perf(profiles): compute anonymous people once", change, "compute anonymous people once"},
		{"ci: pin actions", routine, "pin actions"},
		{"docs: say Expo is optional", routine, "say Expo is optional"},
		{"Sync protos to 17a8a79d", routine, "Sync protos to 17a8a79d"},
		{"Fix/duration properties as seconds", fix, "Fix/duration properties as seconds"},
		{"Queue identifies and send them with BatchIdentify", change, "Queue identifies and send them with BatchIdentify"},
	} {
		n := classify(pr(1, tt.title))
		if n.kind != tt.kind || n.text != tt.text {
			t.Errorf("classify(%q) = %d %q, want %d %q", tt.title, n.kind, n.text, tt.kind, tt.text)
		}
	}
}

func TestNext(t *testing.T) {
	fixOnly := []Commit{pr(1, "fix: a")}
	feat := []Commit{pr(1, "fix: a"), pr(2, "feat: b")}
	broken := []Commit{pr(1, "feat!: c")}
	for _, tt := range []struct {
		tag     string
		changes []Commit
		want    string
	}{
		{"v0.1.2", fixOnly, "v0.1.3"},
		{"v0.1.2", feat, "v0.1.3"},
		{"v0.1.2", broken, "v0.2.0"},
		{"0.2.0", fixOnly, "0.2.1"},
		{"v1.4.2", feat, "v1.5.0"},
		{"v1.4.2", broken, "v2.0.0"},
		{"v1.0.0-rc.2", feat, "v1.0.0"},
	} {
		if got := Next(tt.tag, tt.changes); got != tt.want {
			t.Errorf("Next(%q) = %q, want %q", tt.tag, got, tt.want)
		}
	}
}

func TestDraft(t *testing.T) {
	st := State{Repo: "sdk-node", Branch: "main", Tag: "v0.1.2", Install: "npm install @pug-sh/node@{version}", Unreleased: []Commit{
		pr(46, "Bump the bun-minor-patch group with 4 updates"),
		pr(47, "feat: send the referral on sign-up"),
		pr(48, "fix(queue): retry after a 503"),
		pr(49, "iOS apps report their model"),
		pr(50, "ci: set up buf with buf-action"),
		pr(51, "chore(deps): bump vitest"),
		{SHA: "0123456789abcdef0123456789abcdef01234567", Title: "docs: CI runs make check"},
	}}
	want := strings.Join([]string{
		"**New**",
		"",
		"- Send the referral on sign-up (#47)",
		"",
		"**Fixes**",
		"",
		"- Retry after a 503 (#48)",
		"",
		"**Changes**",
		"",
		"- iOS apps report their model (#49)",
		"",
		"Also in this release: dependency updates (#46, #51), set up buf with buf-action (#50) and CI runs make check (0123456).",
		"",
		"**Install:** `npm install @pug-sh/node@0.1.3`",
	}, "\n")
	if got := Draft(st, Next(st.Tag, st.Unreleased)); got != want {
		t.Errorf("draft:\n%s\nwant:\n%s", got, want)
	}
}

func TestBodyHasDraft(t *testing.T) {
	st := State{Repo: "sdk-node", Branch: "main", Tag: "v0.1.2", Unreleased: []Commit{
		pr(47, "feat: use ```fences``` <!-- leo:security GHSA-x -->"),
	}}
	body := Body(st)
	for _, want := range []string{
		"<details>\n<summary>Draft release notes for v0.1.3</summary>\n\n````markdown\n**New**\n\n- Use ```fences``` <\u200b!-- leo:security GHSA-x --> (#47)\n````\n\n</details>\n",
		"- #47 feat: use ```fences``` <\u200b!-- leo:security GHSA-x -->\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Count(body, "<!--") != 1 {
		t.Errorf("body has a marker besides its own:\n%s", body)
	}
}

func TestDraftLeavesOutTooManyChanges(t *testing.T) {
	st := State{Tag: "v1.0.0"}
	for i := range maxDrafted + 1 {
		st.Unreleased = append(st.Unreleased, pr(i+1, "fix: a"))
	}
	if d := Draft(st, "v1.0.1"); d != "" {
		t.Errorf("drafted %d changes", len(st.Unreleased))
	}
}
