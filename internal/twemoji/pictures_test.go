package twemoji

import (
	"fmt"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
)

func TestPathOf(t *testing.T) {
	for stem, want := range map[string]string{
		"1f680":       "1f680.svg",
		"1f1ee-1f1f3": "flags/1f1ee-1f1f3.svg", // India
		"1f1ea-1f1fa": "flags/1f1ea-1f1fa.svg", // the EU
		"1f1e6-1f1ff": "flags/1f1e6-1f1ff.svg", // the first and the last letter
		"1f1e5-1f1ff": "1f1e5-1f1ff.svg",
		"1f1e6-1f200": "1f1e6-1f200.svg",
		"1f1e6":       "1f1e6.svg",
		// England's flag and the pirate flag are ordinary emoji.
		"1f3f4-e0067-e0062-e0065-e006e-e0067-e007f": "1f3f4-e0067-e0062-e0065-e006e-e0067-e007f.svg",
		"1f3f4-200d-2620-fe0f":                      "1f3f4-200d-2620-fe0f.svg",
	} {
		if got := pathOf(stem); got != want {
			t.Errorf("pathOf(%q) = %q, want %q", stem, got, want)
		}
	}
}

// listing is a release's directory of n pictures, eye in speech bubble among them, and more.
func listing(n int, more ...gh.TreeEntry) []gh.TreeEntry {
	files := []gh.TreeEntry{{Path: "1f441-200d-1f5e8.svg", Mode: "100644", Type: "blob", SHA: "eye"}}
	for i := range n - 1 {
		files = append(files, gh.TreeEntry{Path: fmt.Sprintf("%x.svg", 0x20000+i), Mode: "100644", Type: "blob", SHA: fmt.Sprint("b", i)})
	}
	return append(files, more...)
}

func TestPick(t *testing.T) {
	want, err := pick(listing(4000,
		gh.TreeEntry{Path: "1f1ee-1f1f3.svg", Mode: "100755", Type: "blob", SHA: "india"},
		gh.TreeEntry{Path: "README.md", Mode: "100644", Type: "blob", SHA: "readme"},
	))
	if err != nil {
		t.Fatal(err)
	}
	// The release's pictures, and eye in speech bubble's second name.
	if len(want) != 4002 {
		t.Errorf("picked %d pictures, want 4002", len(want))
	}
	for path, p := range map[string]picture{
		"flags/1f1ee-1f1f3.svg":          {File: "1f1ee-1f1f3.svg", Blob: "india"},
		"1f441-200d-1f5e8.svg":           {File: "1f441-200d-1f5e8.svg", Blob: "eye"},
		"1f441-fe0f-200d-1f5e8-fe0f.svg": {File: "1f441-200d-1f5e8.svg", Blob: "eye"},
	} {
		if want[path] != p {
			t.Errorf("%s = %+v, want %+v", path, want[path], p)
		}
	}

	// A release that gives eye in speech bubble the name the app looks for needs no copy.
	own := gh.TreeEntry{Path: "1f441-fe0f-200d-1f5e8-fe0f.svg", Mode: "100644", Type: "blob", SHA: "own"}
	want, err = pick(listing(4000, own))
	if err != nil || want["1f441-fe0f-200d-1f5e8-fe0f.svg"] != (picture{File: own.Path, Blob: "own"}) {
		t.Errorf("a release with its own file: %+v, %v", want["1f441-fe0f-200d-1f5e8-fe0f.svg"], err)
	}
}

func TestPickRefuses(t *testing.T) {
	file := func(path, mode, kind string) []gh.TreeEntry {
		return listing(4000, gh.TreeEntry{Path: path, Mode: mode, Type: kind, SHA: "x"})
	}
	for _, tt := range []struct {
		name  string
		files []gh.TreeEntry
		want  string
	}{
		{"a word", file("rocket.svg", "100644", "blob"), "rocket.svg isn't named by code points"},
		{"uppercase", file("1F680.svg", "100644", "blob"), "1F680.svg isn't named by code points"},
		{"a stray hyphen", file("1f680-.svg", "100644", "blob"), "1f680-.svg isn't named by code points"},
		{"a path", file("../1f680.svg", "100644", "blob"), "../1f680.svg isn't named by code points"},
		{"a symlink", file("1f680.svg", "120000", "blob"), "1f680.svg has mode 120000, so it isn't a plain file"},
		{"a submodule", file("1f680.svg", "160000", "commit"), "1f680.svg has mode 160000, so it isn't a plain file"},
		{"a directory", file("1f680.svg", "040000", "tree"), "1f680.svg has mode 040000, so it isn't a plain file"},
		{"too few pictures", listing(3999), "it has 3999 pictures, fewer than 4000"},
		{"no eye in speech bubble", listing(4001)[1:], "it has no 1f441-200d-1f5e8.svg, which the app keeps under a second name"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if want, err := pick(tt.files); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("pick = %d pictures, %v; want %q", len(want), err, tt.want)
			}
		})
	}
}

func TestListOf(t *testing.T) {
	got := listOf(map[string]picture{
		"1f680.svg":             {},
		"flags/1f1ee-1f1f3.svg": {},
		"1f441-200d-1f5e8.svg":  {},
		"a9.svg":                {},
	})
	if want := "1f1ee-1f1f3\n1f441-200d-1f5e8\n1f680\na9\n"; string(got) != want {
		t.Errorf("listOf = %q, want %q", got, want)
	}
}

func TestOnlyDraws(t *testing.T) {
	const open = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 36 36">`
	for _, ok := range []string{
		open + `<path fill="#EF9645" d="M1 1h1"/></svg>`,
		open + `<defs><linearGradient id="a"><stop offset="0"/></linearGradient><linearGradient id="b" xlink:href="#a"/></defs>` +
			`<g clip-path="url(#c)" transform="rotate(45 18 18)"><circle fill="url(#b)" r="1"/></g></svg>`,
		"\n" + open + "\n  <g/>\n</svg>\n",
	} {
		if err := onlyDraws([]byte(ok)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, tt := range []struct {
		name, svg, want string
	}{
		{"a script", open + `<script>alert(1)</script></svg>`, "it has a <script> element"},
		{"HTML inside", open + `<foreignObject/></svg>`, "it has a <foreignObject> element"},
		{"a link", open + `<a href="#x"/></svg>`, "it has a <a> element"},
		{"an image", open + `<image href="#x"/></svg>`, "it has a <image> element"},
		{"an allowed name from elsewhere", open + `<h:path xmlns:h="http://www.w3.org/1999/xhtml"/></svg>`, "it has a <path> element from http://www.w3.org/1999/xhtml"},
		{"an event handler", open + `<path onclick="alert(1)"/></svg>`, "it has an onclick handler"},
		{"an event handler on the root", `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`, "it has an onload handler"},
		{"a reference out of the file", open + `<linearGradient xlink:href="https://example.com/a.svg#b"/></svg>`, `it refers to "https://example.com/a.svg#b"`},
		{"a plain href out of the file", open + `<linearGradient href="b.svg#b"/></svg>`, `it refers to "b.svg#b"`},
		{"another base", `<svg xmlns="http://www.w3.org/2000/svg" xml:base="https://example.com/a.svg"/>`, "it has an xml:base attribute"},
		{"paint from outside", open + `<path fill="url(https://example.com/a.svg#b)"/></svg>`, `it has fill="url(https://example.com/a.svg#b)"`},
		{"paint from outside, with a space in its quotes", open + `<path fill="url(' https://example.com/a.svg#b')"/></svg>`, `it has fill="url(' https://example.com/a.svg#b')"`},
		{"paint from outside, in other letters", open + `<path fill="URL(a.svg#b)"/></svg>`, `it has fill="URL(a.svg#b)"`},
		{"paint from outside, behind a CSS escape", open + `<path fill="u\72l(https://example.com/a.svg#b)"/></svg>`, `it has fill="u\\72l(https://example.com/a.svg#b)"`},
		{"an image without url", open + `<path mask="image-set('https://example.com/a.png' 1x)"/></svg>`, `it has mask="image-set('https://example.com/a.png' 1x)"`},
		{"a style", `<svg xmlns="http://www.w3.org/2000/svg" style="background-image:image-set('https://example.com/x.png' 1x)"/>`, "it has a style attribute"},
		{"text before it", `junk` + open + `</svg>`, `it has text, "junk"`},
		{"text after it", open + `</svg>junk`, `it has text, "junk"`},
		{"text in it", open + `junk</svg>`, `it has text, "junk"`},
		{"a comment", open + `<!-- a comment --></svg>`, "it has a comment"},
		{"a doctype", `<!DOCTYPE svg>` + open + `</svg>`, "it has a doctype"},
		{"an entity", open + `&x;</svg>`, "invalid character entity"},
		{"a stylesheet", `<?xml-stylesheet href="a.xsl" type="text/xsl"?>` + open + `</svg>`, "it has a processing instruction, xml-stylesheet"},
		// Another encoding could hide from Leo what a browser would see.
		{"an encoding", `<?xml version="1.0" encoding="UTF-7"?>` + open + `</svg>`, `encoding "UTF-7" declared`},
		{"an XML declaration", `<?xml version="1.0"?>` + open + `</svg>`, "it has a processing instruction, xml"},
		{"not XML", open, "unexpected EOF"},
		{"not UTF-8", open + "\xff</svg>", "invalid UTF-8"},
		{"nothing", "", "it isn't an SVG"},
		{"another root", `<g xmlns="http://www.w3.org/2000/svg"/>`, "it isn't an SVG"},
		{"no namespace", `<svg/>`, "it isn't an SVG"},
		{"two roots", open + `</svg>` + open + `</svg>`, "it isn't an SVG"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := onlyDraws([]byte(tt.svg)); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("onlyDraws = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestRenamed(t *testing.T) {
	to := target{Release: gh.Release{Tag: "v18.0.0"}, Commit: next}
	got, err := renamed([]byte(noticeOf("v17.0.3", old)), to)
	if want := noticeOf("v18.0.0", next); err != nil || string(got) != want {
		t.Errorf("renamed = %q, %v; want %q", got, err, want)
	}
	// The line may break anywhere.
	wrapped := "release\nv17.0.3,\ncommit `" + old + "`."
	if got, err := renamed([]byte(wrapped), to); err != nil || string(got) != "release\nv18.0.0,\ncommit `"+next+"`." {
		t.Errorf("renamed a wrapped notice to %q, %v", got, err)
	}

	for _, tt := range []struct {
		name, notice string
		to           target
		want         string
	}{
		{"no release", "# Twemoji\n", to, "public/twemoji/NOTICE.md doesn't name one release and commit"},
		{"two releases", noticeOf("v17.0.3", old) + noticeOf("v17.0.3", old), to, "public/twemoji/NOTICE.md doesn't name one release and commit"},
		{"a moved tag", noticeOf("v17.0.3", old), target{Release: gh.Release{Tag: "v17.0.3"}, Commit: next},
			"v17.0.3 is now 18a00000, not b6b55fef, which public/twemoji/NOTICE.md names"},
	} {
		if got, err := renamed([]byte(tt.notice), tt.to); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: renamed = %q, %v; want %q", tt.name, got, err, tt.want)
		}
	}

	// The same release at the same commit leaves the notice as it is.
	same := target{Release: gh.Release{Tag: "v17.0.3"}, Commit: old}
	if got, err := renamed([]byte(noticeOf("v17.0.3", old)), same); err != nil || string(got) != noticeOf("v17.0.3", old) {
		t.Errorf("renamed to the same release = %q, %v", got, err)
	}
}
