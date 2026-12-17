package gh_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

func TestOnBranch(t *testing.T) {
	for _, tt := range []struct {
		status string
		on     bool
	}{
		{"ahead", true},
		{"identical", true},
		{"behind", false},
		{"diverged", false},
	} {
		s := ghtest.New(t)
		s.REST("GET", "/repos/pug-sh/pug/compare/abc...main", 200, fmt.Sprintf(`{"status": %q}`, tt.status))
		c, _ := s.Client(true)
		if on, err := c.OnBranch(context.Background(), "pug", "abc", "main"); err != nil || on != tt.on {
			t.Errorf("OnBranch when main is %s = %v, %v; want %v", tt.status, on, err, tt.on)
		}
	}

	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/pug/compare/abc...main", 404, `{"message": "Not Found"}`)
	c, _ := s.Client(true)
	if on, err := c.OnBranch(context.Background(), "pug", "abc", "main"); err == nil {
		t.Errorf("OnBranch of a commit GitHub doesn't know = %v, nil", on)
	}
}

func TestDirSHA(t *testing.T) {
	readme := `{"type": "file", "name": "README.md", "path": "testdata/README.md", "sha": "f1"}`
	for _, tt := range []struct {
		name    string
		status  int
		body    string
		want    string
		wantErr bool
	}{
		{"listed", 200, `[` + readme + `, {"type": "dir", "name": "sdk-captures", "path": "testdata/sdk-captures", "sha": "abc"}]`, "abc", false},
		{"not listed", 200, `[` + readme + `]`, "", false},
		{"a file of that name", 200, `[{"type": "file", "name": "sdk-captures", "path": "testdata/sdk-captures", "sha": "f2"}]`, "", false},
		{"parent is a file", 200, `{"type": "file", "name": "testdata", "path": "testdata", "sha": "f3", "encoding": "base64", "content": ""}`, "", false},
		{"no parent", 404, `{"message": "Not Found"}`, "", false},
		{"server error", 500, `{"message": "Server Error"}`, "", true},
	} {
		s := ghtest.New(t)
		s.REST("GET", "/repos/pug-sh/pug/contents/testdata?ref=v0.0.72", tt.status, tt.body)
		c, _ := s.Client(true)
		got, err := c.DirSHA(context.Background(), "pug", "v0.0.72", "testdata/sdk-captures")
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("%s: DirSHA = %q, %v; want %q, error %v", tt.name, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestTreeListsRecursively(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/pug/git/trees/abc?recursive=1", 200, `{"sha": "abc", "truncated": false, "tree": [
	  {"path": "sdk-go/0.0.3", "mode": "040000", "type": "tree", "sha": "t1"},
	  {"path": "sdk-go/0.0.3/events.json", "mode": "100644", "type": "blob", "sha": "b1", "size": 12}
	]}`)
	c, _ := s.Client(true)
	got, err := c.Tree(context.Background(), "pug", "abc")
	if err != nil {
		t.Fatal(err)
	}
	want := []gh.TreeEntry{
		{Path: "sdk-go/0.0.3", Mode: "040000", Type: "tree", SHA: "t1"},
		{Path: "sdk-go/0.0.3/events.json", Mode: "100644", Type: "blob", SHA: "b1"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Tree = %+v, want %+v", got, want)
	}

	s = ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/pug/git/trees/abc?recursive=1", 200, `{"sha": "abc", "truncated": true, "tree": []}`)
	c, _ = s.Client(true)
	if got, err := c.Tree(context.Background(), "pug", "abc"); err == nil {
		t.Errorf("Tree of a truncated listing = %+v, nil", got)
	}
}

func TestSubtree(t *testing.T) {
	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/app/git/trees/root", 200, `{"sha": "root", "tree": [
	  {"path": "public", "mode": "040000", "type": "tree", "sha": "public1"}, {"path": "README.md", "mode": "100644", "type": "blob", "sha": "b"}]}`)
	s.REST("GET", "/repos/pug-sh/app/git/trees/public1", 200, `{"sha": "public1", "tree": [
	  {"path": "twemoji", "mode": "040000", "type": "tree", "sha": "twemoji1"}, {"path": "robots.txt", "mode": "100644", "type": "blob", "sha": "r"}]}`)
	c, _ := s.Client(true)
	for dir, want := range map[string]string{
		"public/twemoji":    "twemoji1",
		"public":            "public1",
		"public/robots.txt": "", // a file
		"src/lib":           "",
	} {
		if got, err := c.Subtree(context.Background(), "app", "root", dir); err != nil || got != want {
			t.Errorf("Subtree(%q) = %q, %v; want %q", dir, got, err, want)
		}
	}
}

// treeCall is the body of a request to create a tree.
type treeCall struct {
	BaseTree string `json:"base_tree"`
	Tree     []struct {
		Path    string  `json:"path"`
		Mode    string  `json:"mode"`
		Type    string  `json:"type"`
		Content *string `json:"content"`
		SHA     *string `json:"sha"`
	} `json:"tree"`
}

// createTree writes changes on top of basetree, and returns the calls that created trees and the
// number of those that created blobs. Each new tree is newtree, and each blob is blob.
func createTree(t *testing.T, changes []gh.Change) ([]treeCall, int) {
	t.Helper()
	s := ghtest.New(t)
	s.REST("POST", "/repos/pug-sh/app/git/trees", 201, `{"sha": "newtree"}`)
	s.REST("POST", "/repos/pug-sh/app/git/blobs", 201, `{"sha": "blob"}`)
	c, _ := s.Client(false)
	if tree, err := c.CreateTree(context.Background(), "app", "basetree", changes); err != nil || tree != "newtree" {
		t.Fatalf("CreateTree = %q, %v", tree, err)
	}
	var calls []treeCall
	for _, body := range s.Sent("POST", "/repos/pug-sh/app/git/trees") {
		var call treeCall
		if err := json.Unmarshal([]byte(body), &call); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
	}
	return calls, len(s.Sent("POST", "/repos/pug-sh/app/git/blobs"))
}

func TestCreateTreeSendsTextInTheCall(t *testing.T) {
	calls, blobs := createTree(t, []gh.Change{
		{Path: "a.svg", Mode: "100644", Content: []byte("<svg>\u00e9</svg>\n")},
		{Path: "run.sh", Mode: "100755", Content: []byte("#!/bin/sh\n")},
		{Path: "old.svg", Mode: "100644", Deleted: true},
	})
	if len(calls) != 1 || blobs != 0 {
		t.Fatalf("%d tree calls and %d blobs, want 1 and 0", len(calls), blobs)
	}
	if calls[0].BaseTree != "basetree" || len(calls[0].Tree) != 3 {
		t.Fatalf("call = %+v", calls[0])
	}
	a, run, old := calls[0].Tree[0], calls[0].Tree[1], calls[0].Tree[2]
	if a.Path != "a.svg" || a.Mode != "100644" || a.Type != "blob" || a.SHA != nil || a.Content == nil || *a.Content != "<svg>\u00e9</svg>\n" {
		t.Errorf("a.svg = %+v", a)
	}
	if run.Mode != "100755" || run.SHA != nil || run.Content == nil || *run.Content != "#!/bin/sh\n" {
		t.Errorf("run.sh = %+v", run)
	}
	// A null sha deletes a file.
	if old.Path != "old.svg" || old.SHA != nil || old.Content != nil {
		t.Errorf("old.svg = %+v", old)
	}
}

// Each call builds on the tree of the one before.
func TestCreateTreeSplitsManyFiles(t *testing.T) {
	var changes []gh.Change
	for i := range 250 {
		changes = append(changes, gh.Change{Path: fmt.Sprintf("%d.svg", i), Mode: "100644", Content: []byte("<svg/>")})
	}
	calls, blobs := createTree(t, changes)
	if len(calls) != 3 || blobs != 0 {
		t.Fatalf("%d tree calls and %d blobs, want 3 and 0", len(calls), blobs)
	}
	var paths []string
	for i, want := range []struct {
		base  string
		files int
	}{{"basetree", 100}, {"newtree", 100}, {"newtree", 50}} {
		if calls[i].BaseTree != want.base || len(calls[i].Tree) != want.files {
			t.Errorf("call %d has %d files on %s, want %d on %s", i, len(calls[i].Tree), calls[i].BaseTree, want.files, want.base)
		}
		for _, e := range calls[i].Tree {
			paths = append(paths, e.Path)
		}
	}
	if !slices.EqualFunc(paths, changes, func(path string, ch gh.Change) bool { return path == ch.Path }) {
		t.Errorf("wrote %d files, not each of the %d once and in order", len(paths), len(changes))
	}
}

func TestCreateTreeSplitsLargeCalls(t *testing.T) {
	var changes []gh.Change
	for i := range 12 {
		changes = append(changes, gh.Change{Path: fmt.Sprintf("%d.svg", i), Mode: "100644", Content: bytes.Repeat([]byte("x"), 90_000)})
	}
	calls, _ := createTree(t, changes)
	if len(calls) != 2 || len(calls[0].Tree) != 11 || len(calls[1].Tree) != 1 {
		t.Errorf("%d calls, want 11 files, which is 990 KB, and then 1", len(calls))
	}
}

func TestCreateTreeSendsOtherFilesAsBlobs(t *testing.T) {
	for _, tt := range []struct {
		name    string
		content []byte
	}{
		{"empty", nil},
		{"not UTF-8", []byte("\xff\xfe<svg/>")},
		{"a NUL byte", []byte("a\x00b")},
		{"over 100 KB", []byte(strings.Repeat("x", 100_001))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls, blobs := createTree(t, []gh.Change{{Path: "a", Mode: "100644", Content: tt.content}})
			if blobs != 1 || len(calls) != 1 {
				t.Fatalf("%d tree calls and %d blobs, want 1 and 1", len(calls), blobs)
			}
			if e := calls[0].Tree[0]; e.Content != nil || e.SHA == nil || *e.SHA != "blob" {
				t.Errorf("entry = %+v", e)
			}
		})
	}
}
