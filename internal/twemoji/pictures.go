package twemoji

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/pug-sh/leo/internal/gh"
)

// What Leo keeps in the app: a picture for each emoji, the list of the emoji that have one, which
// the app's code reads, and the notice that names the release the pictures come from.
const (
	picturesDir = "public/twemoji"
	listFile    = "src/lib/twemoji-manifest.txt"
	noticeFile  = picturesDir + "/NOTICE.md"
)

// picture is a picture of a release: its file there, and the file's blob.
type picture struct {
	File string
	Blob string
}

// fewest is how few pictures a release may have. v17.0.3 has 4,009, every one of v15.1.0's among
// them, so fewer means a release that lost files.
const fewest = 4000

// Twemoji names a file by its emoji's code points, without U+FE0F unless the emoji holds a
// zero-width joiner. Eye in speech bubble holds one, but its file's name still drops U+FE0F. The
// app looks every emoji up by the rule, so it keeps a copy of that file under the name the rule
// gives.
const (
	eyeFile = "1f441-200d-1f5e8.svg"
	eyeCopy = "1f441-fe0f-200d-1f5e8-fe0f.svg"
)

var (
	stemRE = regexp.MustCompile(`^[0-9a-f]+(-[0-9a-f]+)*$`)
	// flagRE matches a pair of regional indicators: a country's flag, or one like the EU's.
	flagRE = regexp.MustCompile(`^1f1(e[6-9a-f]|f[0-9a-f])-1f1(e[6-9a-f]|f[0-9a-f])$`)
)

// pathOf is where the app keeps the picture called stem, below picturesDir. The app's twemojiPath
// has the same rule, and its tests fail on a picture kept anywhere else.
func pathOf(stem string) string {
	if flagRE.MatchString(stem) {
		return "flags/" + stem + ".svg"
	}
	return stem + ".svg"
}

func stemOf(p string) string { return strings.TrimSuffix(path.Base(p), ".svg") }

// pick returns the pictures that the app should hold, by their path below picturesDir, from what's
// in a release's directory of SVGs.
func pick(files []gh.TreeEntry) (map[string]picture, error) {
	want := map[string]picture{}
	for _, f := range files {
		stem, ok := strings.CutSuffix(f.Path, ".svg")
		if !ok {
			continue
		}
		if !stemRE.MatchString(stem) {
			return nil, fmt.Errorf("%s isn't named by code points, so the app couldn't find it", f.Path)
		}
		if f.Mode != "100644" && f.Mode != "100755" {
			return nil, fmt.Errorf("%s has mode %s, so it isn't a plain file", f.Path, f.Mode)
		}
		want[pathOf(stem)] = picture{File: f.Path, Blob: f.SHA}
	}
	if len(want) < fewest {
		return nil, fmt.Errorf("it has %d pictures, fewer than %d", len(want), fewest)
	}
	eye, ok := want[eyeFile]
	if !ok {
		return nil, fmt.Errorf("it has no %s, which the app keeps under a second name", eyeFile)
	}
	if _, ok := want[eyeCopy]; !ok {
		want[eyeCopy] = eye
	}
	return want, nil
}

// listOf is the app's list of the emoji that have a picture: the name of each, a line each, sorted.
func listOf(want map[string]picture) []byte {
	stems := make([]string, 0, len(want))
	for p := range want {
		stems = append(stems, stemOf(p))
	}
	slices.Sort(stems)
	return []byte(strings.Join(stems, "\n") + "\n")
}

const version = `v?\d+\.\d+\.\d+`

var (
	versionRE = regexp.MustCompile(`^` + version + `$`)
	// releaseRE matches the words of the app's notice that name the release. They may break across
	// lines.
	releaseRE = regexp.MustCompile(`release\s+(` + version + "),\\s+commit\\s+`([0-9a-f]{40})`")
)

// renamed returns the app's notice with the release to in place of the one it names. It refuses
// the release the notice names if that's now another commit, since a tag can be moved to other
// pictures.
func renamed(notice []byte, to target) ([]byte, error) {
	found := releaseRE.FindAllSubmatchIndex(notice, -1)
	if len(found) != 1 {
		return nil, fmt.Errorf("%s doesn't name one release and commit, in the words \"release v1.2.3, commit `<sha>`\"", noticeFile)
	}
	m := found[0]
	tag, commit := string(notice[m[2]:m[3]]), string(notice[m[4]:m[5]])
	if tag == to.Tag && commit != to.Commit {
		return nil, fmt.Errorf("%s is now %s, not %s, which %s names", tag, gh.Short(to.Commit), gh.Short(commit), noticeFile)
	}
	return slices.Concat(notice[:m[2]], []byte(to.Tag), notice[m[3]:m[4]], []byte(to.Commit), notice[m[5]:]), nil
}

const svgSpace = "http://www.w3.org/2000/svg"

// drawing are the elements that draw, and do nothing else. The app's test of its pictures has the
// same ones.
var drawing = map[string]bool{
	"svg": true, "g": true, "defs": true, "clipPath": true, "mask": true,
	"path": true, "circle": true, "ellipse": true, "rect": true, "polygon": true, "polyline": true, "line": true,
	"linearGradient": true, "radialGradient": true, "stop": true,
}

// paintRE matches the one way a value may point at something: an id in the same file, such as a
// gradient's.
var paintRE = regexp.MustCompile(`^url\(#[A-Za-z0-9_-]+\)$`)

// onlyDraws returns why a file isn't an SVG that draws and does nothing else, or nil. The app
// serves its pictures from its own origin, where an SVG opened at its address runs as a page.
func onlyDraws(svg []byte) error {
	d := xml.NewDecoder(bytes.NewReader(svg))
	notSVG := errors.New("it isn't an SVG")
	depth, roots := 0, 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			if roots != 1 {
				return notSVG
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
				if t.Name != (xml.Name{Space: svgSpace, Local: "svg"}) {
					return notSVG
				}
			}
			depth++
			if err := elementOnlyDraws(t); err != nil {
				return err
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if text := bytes.TrimSpace(t); len(text) > 0 {
				return fmt.Errorf("it has text, %q", text[:min(len(text), 40)])
			}
		case xml.Comment:
			return errors.New("it has a comment")
		case xml.ProcInst:
			return fmt.Errorf("it has a processing instruction, %s", t.Target)
		case xml.Directive:
			return errors.New("it has a doctype")
		}
	}
}

func elementOnlyDraws(e xml.StartElement) error {
	if e.Name.Space != svgSpace {
		return fmt.Errorf("it has a <%s> element from %s", e.Name.Local, e.Name.Space)
	}
	if !drawing[e.Name.Local] {
		return fmt.Errorf("it has a <%s> element", e.Name.Local)
	}
	for _, a := range e.Attr {
		switch {
		case strings.HasPrefix(strings.ToLower(a.Name.Local), "on"):
			return fmt.Errorf("it has an %s handler", a.Name.Local)
		case a.Name.Local == "style":
			return errors.New("it has a style attribute")
		// With another base, even #id can mean another file.
		case a.Name.Local == "base":
			return errors.New("it has an xml:base attribute")
		case a.Name.Local == "href" && !strings.HasPrefix(a.Value, "#"):
			return fmt.Errorf("it refers to %q", a.Value)
		// CSS has many ways to name another file: in url(), in a string, as image-set() takes, or
		// spelled with escapes. So the only one allowed is paintRE's.
		case strings.ContainsAny(a.Value, `\'"`), strings.Contains(strings.ToLower(a.Value), "url") && !paintRE.MatchString(a.Value):
			return fmt.Errorf("it has %s=%q", a.Name.Local, a.Value)
		}
	}
	return nil
}
