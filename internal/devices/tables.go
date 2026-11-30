package devices

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/scanner"
	"go/token"
	"maps"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/git"
)

// Dir holds the tables: the Go files in it named *_gen.go.
const Dir = "internal/devicenames"

var (
	tableName = regexp.MustCompile(`^[a-z0-9_]+_gen\.go$`)
	commitRE  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// The generator prints these once it has written the tables. If pug changes either line, pull
	// requests lose the lists' versions without failing, so change these with it.
	googleLine  = regexp.MustCompile(`(?m)^Google's list of (.+): \d+ models$`)
	appleDBLine = regexp.MustCompile(`(?m)^AppleDB at (\S+): \d+ identifiers$`)
)

func isTable(p string) bool { return path.Dir(p) == Dir && tableName.MatchString(path.Base(p)) }

func isCommit(s string) bool { return commitRE.MatchString(s) }

// vet refuses any change but new content for a table. The generate job read data from outside
// pug, so its diff may change nothing else.
func vet(ch gh.Change) error {
	switch {
	case !isTable(ch.Path):
		return fmt.Errorf("the generate job changed %s, which a device-names sync never does", ch.Path)
	case ch.Deleted:
		return fmt.Errorf("the generate job deleted %s", ch.Path)
	case ch.Mode != "100644":
		return fmt.Errorf("the generate job gave %s mode %s", ch.Path, ch.Mode)
	}
	return nil
}

// tables maps the path of each table to its blob.
type tables map[string]string

// tablesAt lists the tables in the tree treeish of the repo in dir.
func tablesAt(ctx context.Context, dir, treeish string) (tables, error) {
	out, err := git.Run(ctx, dir, "ls-tree", "-z", treeish, "--", Dir+"/")
	if err != nil {
		return nil, err
	}
	t := tables{}
	for entry := range strings.SplitSeq(string(out), "\x00") {
		meta, p, _ := strings.Cut(entry, "\t")
		if f := strings.Fields(meta); len(f) == 3 && f[1] == "blob" && isTable(p) {
			t[p] = f[2]
		}
	}
	return t, nil
}

// sameCode reports whether two sets of tables differ at most in their comments. readA and readB
// read the blobs of a and b.
func sameCode(a, b tables, readA, readB func(blob string) ([]byte, error)) (bool, error) {
	if len(a) != len(b) {
		return false, nil
	}
	for _, p := range slices.Sorted(maps.Keys(a)) {
		blobB, ok := b[p]
		if !ok {
			return false, nil
		}
		if a[p] == blobB {
			continue
		}
		srcA, err := readA(a[p])
		if err != nil {
			return false, err
		}
		srcB, err := readB(blobB)
		if err != nil {
			return false, err
		}
		if !bytes.Equal(code(srcA), code(srcB)) {
			return false, nil
		}
	}
	return true, nil
}

// dataOnly reports whether a table's code is a package clause and one string constant, and no line
// of it starts with //go:. go generate reads lines, not Go, so a //go:generate line runs its
// command even inside a string or a block comment.
func dataOnly(src []byte) bool {
	for line := range bytes.Lines(src) {
		if bytes.HasPrefix(bytes.TrimLeft(line, " \t"), []byte("//go:")) {
			return false
		}
	}
	want := []token.Token{token.PACKAGE, token.IDENT, token.SEMICOLON, token.CONST, token.IDENT, token.ASSIGN, token.STRING, token.SEMICOLON}
	bad := false
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, func(token.Position, string) { bad = true }, 0)
	for i := 0; ; i++ {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return i == len(want) && !bad
		}
		if i == len(want) || tok != want[i] || (i == 1 && lit != "devicenames") {
			return false
		}
	}
}

// code is a Go file's tokens without its comments, one per line.
func code(src []byte) []byte {
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, nil, 0)
	var b bytes.Buffer
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return b.Bytes()
		}
		if lit == "" || tok == token.SEMICOLON {
			lit = tok.String()
		}
		b.WriteString(lit)
		b.WriteByte('\n')
	}
}

// digest names a set of tables by their code.
func digest(t tables, read func(blob string) ([]byte, error)) (string, error) {
	h := sha256.New()
	for _, p := range slices.Sorted(maps.Keys(t)) {
		src, err := read(t[p])
		if err != nil {
			return "", err
		}
		c := code(src)
		fmt.Fprintf(h, "%s %d\n", p, len(c))
		h.Write(c)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sources are the versions of the lists the tables came from, as the generator printed them: the
// Last-Modified date of Google's list, and AppleDB's commit.
type sources struct {
	google  time.Time
	appleDB string
}

// readSources reads the generator's lines "Google's list of <HTTP date>: <n> models" and "AppleDB
// at <commit>: <n> identifiers" in the generate job's log. A value that doesn't parse is left out.
func readSources(log []byte) sources {
	var s sources
	if at, err := http.ParseTime(lastMatch(googleLine, log)); err == nil {
		s.google = at
	}
	if commit := lastMatch(appleDBLine, log); isCommit(commit) {
		s.appleDB = commit
	}
	return s
}

func lastMatch(re *regexp.Regexp, log []byte) string {
	all := re.FindAllSubmatch(log, -1)
	if len(all) == 0 {
		return ""
	}
	return string(all[len(all)-1][1])
}

func (s sources) googleText(markdown bool) string {
	switch {
	case !s.google.IsZero():
		return "Google's list as published on " + s.google.UTC().Format(time.DateOnly)
	case markdown:
		return "Google's list (the generator printed no date for it)"
	}
	return "Google's list"
}

func (s sources) appleDBText(markdown bool) string {
	switch {
	case s.appleDB != "" && markdown:
		return fmt.Sprintf("AppleDB at commit [`%s`](https://github.com/littlebyteorg/appledb/tree/%s/deviceFiles)", s.appleDB[:7], s.appleDB)
	case s.appleDB != "":
		return "AppleDB at " + s.appleDB
	case markdown:
		return "AppleDB (the generator printed no commit for it)"
	}
	return "AppleDB"
}

// lineCounts returns how many lines each staged file gains and loses, by path.
func lineCounts(ctx context.Context, dir string) (map[string][2]int, error) {
	out, err := git.Run(ctx, dir, "diff", "--cached", "--numstat", "--no-renames", "-z")
	if err != nil {
		return nil, err
	}
	counts := map[string][2]int{}
	for entry := range strings.SplitSeq(string(out), "\x00") {
		f := strings.SplitN(entry, "\t", 3)
		if len(f) != 3 {
			continue
		}
		added, errA := strconv.Atoi(f[0])
		removed, errR := strconv.Atoi(f[1])
		if errA == nil && errR == nil {
			counts[f[2]] = [2]int{added, removed}
		}
	}
	return counts, nil
}
