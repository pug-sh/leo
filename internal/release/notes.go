package release

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/mod/semver"

	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh"
)

type kind int

const (
	breaking kind = iota
	feature
	fix
	change
	dependency
	routine
)

var conventionalRE = regexp.MustCompile(`^([A-Za-z]+)(?:\(([^)]*)\))?(!)?:\s*(.+)$`)

// note is one change in the draft: what it says, and the pull request or commit it came in.
type note struct {
	kind kind
	text string
	ref  string
}

// classify sorts a change by its conventional-commit type. A title without one is a change for a
// person to sort, unless it reads as a dependency bump, a fix or one of Leo's proto syncs.
func classify(c Commit) note {
	n := note{text: c.Title, ref: "#" + strconv.Itoa(c.PR)}
	if c.PR == 0 {
		n.ref = c.SHA[:7]
	}
	m := conventionalRE.FindStringSubmatch(c.Title)
	if m == nil {
		lower := strings.ToLower(c.Title)
		switch {
		case strings.HasPrefix(lower, "bump "):
			n.kind = dependency
		case strings.HasPrefix(lower, "fix ") || strings.HasPrefix(lower, "fix/"):
			n.kind = fix
		case strings.HasPrefix(lower, "sync protos to "):
			n.kind = routine
		default:
			n.kind = change
		}
		return n
	}
	typ, scope, bang, text := strings.ToLower(m[1]), strings.ToLower(m[2]), m[3], m[4]
	n.text = text
	switch {
	case bang != "":
		n.kind = breaking
	case typ == "deps" || scope == "deps" || scope == "deps-dev":
		n.kind = dependency
	case typ == "feat":
		n.kind = feature
	case typ == "fix":
		n.kind = fix
	case typ == "perf" || typ == "revert":
		n.kind = change
	default:
		n.kind = routine
	}
	return n
}

// maxDrafted keeps the draft, which repeats the list above it, well inside GitHub's limit on an
// issue's length.
const maxDrafted = 100

// Draft returns release notes for st's unreleased changes, in the shape of pug's own: Breaking,
// New, Fixes and Changes sections, a line for the rest, and the Install line. It's empty when
// there are too many changes to draft.
func Draft(st State, next string) string {
	if len(st.Unreleased) == 0 || len(st.Unreleased) > maxDrafted {
		return ""
	}
	sections := map[kind][]note{}
	for _, c := range st.Unreleased {
		n := classify(c)
		sections[n.kind] = append(sections[n.kind], n)
	}
	var b strings.Builder
	for _, s := range []struct {
		kind    kind
		heading string
	}{{breaking, "Breaking"}, {feature, "New"}, {fix, "Fixes"}, {change, "Changes"}} {
		if len(sections[s.kind]) == 0 {
			continue
		}
		fmt.Fprintf(&b, "**%s**\n\n", s.heading)
		for _, n := range sections[s.kind] {
			fmt.Fprintf(&b, "- %s (%s)\n", sentenceCase(n.text), n.ref)
		}
		b.WriteString("\n")
	}
	var also []string
	if deps := sections[dependency]; len(deps) > 0 {
		refs := make([]string, len(deps))
		for i, n := range deps {
			refs[i] = n.ref
		}
		also = append(also, fmt.Sprintf("dependency updates (%s)", strings.Join(refs, ", ")))
	}
	for _, n := range sections[routine] {
		also = append(also, fmt.Sprintf("%s (%s)", lowerFirst(n.text), n.ref))
	}
	if len(also) > 0 {
		fmt.Fprintf(&b, "Also in this release: %s.\n\n", list(also))
	}
	if st.Install != "" {
		fmt.Fprintf(&b, "**Install:** `%s`\n", strings.ReplaceAll(st.Install, config.Placeholder, strings.TrimPrefix(next, "v")))
	}
	return gh.Unmarked(strings.TrimRight(b.String(), "\n"))
}

// draftBlock folds the draft into a collapsed block, as Markdown in a code block, which GitHub
// gives a copy button.
func draftBlock(st State) string {
	next := Next(st.Tag, st.Unreleased)
	draft := Draft(st, next)
	if draft == "" {
		return ""
	}
	fence := gh.CodeFence(draft)
	return fmt.Sprintf("<details>\n<summary>Draft release notes for %s</summary>\n\n%smarkdown\n%s\n%s\n\n</details>\n", next, fence, draft, fence)
}

// Next guesses the version after tag: a patch release, or for a breaking change, a minor release
// before 1.0 and a major one after. From 1.0 on, a new feature makes it a minor release.
func Next(tag string, changes []Commit) string {
	v, ok := Version(tag)
	if !ok {
		return ""
	}
	prefix := ""
	if strings.HasPrefix(tag, "v") {
		prefix = "v"
	}
	core := strings.TrimPrefix(semver.Canonical(v), "v")
	if pre := semver.Prerelease(v); pre != "" {
		return prefix + strings.TrimSuffix(core, pre)
	}
	parts := strings.SplitN(core, ".", 3)
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	patch, _ := strconv.Atoi(parts[2])
	var isBreaking, isFeature bool
	for _, c := range changes {
		switch classify(c).kind {
		case breaking:
			isBreaking = true
		case feature:
			isFeature = true
		}
	}
	switch {
	case isBreaking && major == 0, isFeature && major > 0:
		minor, patch = minor+1, 0
	case isBreaking:
		major, minor, patch = major+1, 0, 0
	default:
		patch++
	}
	return fmt.Sprintf("%s%d.%d.%d", prefix, major, minor, patch)
}

// sentenceCase capitalizes text's first letter, unless the word reads as a name, as iOS does.
func sentenceCase(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if !unicode.IsLower(first) || hasUpperNext(text[size:]) {
		return text
	}
	return string(unicode.ToUpper(first)) + text[size:]
}

// lowerFirst lowercases text's first letter, unless the word reads as an acronym, as CI does.
func lowerFirst(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if !unicode.IsUpper(first) || hasUpperNext(text[size:]) {
		return text
	}
	return string(unicode.ToLower(first)) + text[size:]
}

func hasUpperNext(rest string) bool {
	r, _ := utf8.DecodeRuneInString(rest)
	return unicode.IsUpper(r)
}

func list(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
