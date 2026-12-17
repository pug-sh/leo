package gh

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/go-github/v93/github"
)

// Change is one file a commit adds, modifies or deletes.
type Change struct {
	Path    string
	Mode    string
	Content []byte
	Deleted bool
}

// Branch returns the commit a branch points at, or "" if it doesn't exist.
func (c *Client) Branch(ctx context.Context, repo, branch string) (string, error) {
	ref, _, err := c.rest.Git.GetRef(ctx, Org, repo, "heads/"+branch)
	if isStatus(err, 404) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("%s: read branch %s: %w", repo, branch, err)
	}
	return ref.GetObject().GetSHA(), nil
}

// CommitTree returns the tree of a commit.
func (c *Client) CommitTree(ctx context.Context, repo, sha string) (string, error) {
	commit, _, err := c.rest.Git.GetCommit(ctx, Org, repo, sha)
	if err != nil {
		return "", fmt.Errorf("%s: read commit %s: %w", repo, sha, err)
	}
	return commit.GetTree().GetSHA(), nil
}

// SubtreeSHA returns the tree a commit has at dir, a directory at its root, or "" if it has none.
func (c *Client) SubtreeSHA(ctx context.Context, repo, commit, dir string) (string, error) {
	root, err := c.CommitTree(ctx, repo, commit)
	if err != nil {
		return "", err
	}
	return c.Subtree(ctx, repo, root, dir)
}

// Subtree returns the tree of the directory dir below tree, which may be nested, or "" if there's
// none.
func (c *Client) Subtree(ctx context.Context, repo, tree, dir string) (string, error) {
	return c.subtree(ctx, Org, repo, tree, dir)
}

func (c *Client) subtree(ctx context.Context, owner, repo, tree, dir string) (string, error) {
	for name := range strings.SplitSeq(dir, "/") {
		entries, err := c.tree(ctx, owner, repo, tree, false)
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(entries, func(e TreeEntry) bool { return e.Path == name && e.Type == "tree" })
		if i < 0 {
			return "", nil
		}
		tree = entries[i].SHA
	}
	return tree, nil
}

// DirSHA returns the tree of the directory at path in ref, which may be nested, or "" if there's
// none. It lists path's parent through the contents API: a parent that's missing, a 404, or that
// doesn't list path means none, and any other failure is an error. The contents API lists 1,000
// entries at most, so the parent must hold fewer.
func (c *Client) DirSHA(ctx context.Context, repo, ref, path string) (string, error) {
	parent := ""
	if i := strings.LastIndex(path, "/"); i >= 0 {
		parent = path[:i]
	}
	_, entries, _, err := c.rest.Repositories.GetContents(ctx, Org, repo, parent, &github.RepositoryContentGetOptions{Ref: ref})
	if isStatus(err, 404) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("%s: list %s at %s: %w", repo, parent, Short(ref), err)
	}
	for _, e := range entries {
		if e.GetPath() == path && e.GetType() == "dir" {
			return e.GetSHA(), nil
		}
	}
	return "", nil
}

// TreeEntry is one file or directory in a tree listing.
type TreeEntry struct {
	Path string
	Mode string
	Type string
	SHA  string
}

// Tree lists the tree sha and everything below it. It fails if GitHub truncated the listing.
func (c *Client) Tree(ctx context.Context, repo, sha string) ([]TreeEntry, error) {
	return c.tree(ctx, Org, repo, sha, true)
}

func (c *Client) tree(ctx context.Context, owner, repo, sha string, recursive bool) ([]TreeEntry, error) {
	tree, _, err := c.rest.Git.GetTree(ctx, owner, repo, sha, recursive)
	if err != nil {
		return nil, fmt.Errorf("%s: read tree %s: %w", repoLabel(owner, repo), Short(sha), err)
	}
	if tree.GetTruncated() {
		return nil, fmt.Errorf("%s: tree %s is too large for GitHub to list at once", repoLabel(owner, repo), Short(sha))
	}
	entries := make([]TreeEntry, len(tree.Entries))
	for i, e := range tree.Entries {
		entries[i] = TreeEntry{Path: e.GetPath(), Mode: e.GetMode(), Type: e.GetType(), SHA: e.GetSHA()}
	}
	return entries, nil
}

// repoLabel names a repo in messages: one of pug-sh's by its name alone.
func repoLabel(owner, repo string) string {
	if owner == Org {
		return repo
	}
	return owner + "/" + repo
}

// Files returns the blob of each file directly in dir at ref, by path. It's empty when dir doesn't
// exist.
func (c *Client) Files(ctx context.Context, repo, ref, dir string) (map[string]string, error) {
	_, entries, _, err := c.rest.Repositories.GetContents(ctx, Org, repo, dir, &github.RepositoryContentGetOptions{Ref: ref})
	if isStatus(err, 404) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: list %s at %s: %w", repo, dir, Short(ref), err)
	}
	files := map[string]string{}
	for _, e := range entries {
		if e.GetType() == "file" {
			files[e.GetPath()] = e.GetSHA()
		}
	}
	return files, nil
}

func (c *Client) Blob(ctx context.Context, repo, sha string) ([]byte, error) {
	data, _, err := c.rest.Git.GetBlobRaw(ctx, Org, repo, sha)
	if err != nil {
		return nil, fmt.Errorf("%s: read blob %s: %w", repo, Short(sha), err)
	}
	return data, nil
}

// OnBranch reports whether commit is branch's tip or one of its ancestors.
func (c *Client) OnBranch(ctx context.Context, repo, commit, branch string) (bool, error) {
	cmp, _, err := c.rest.Repositories.CompareCommits(ctx, Org, repo, commit, branch, &github.ListOptions{PerPage: 1})
	if err != nil {
		return false, fmt.Errorf("%s: compare %s...%s: %w", repo, Short(commit), branch, err)
	}
	status := cmp.GetStatus()
	return status == "ahead" || status == "identical", nil
}

// CommitsByOthers reports whether head has commits that base doesn't and that Leo didn't author.
func (c *Client) CommitsByOthers(ctx context.Context, repo, base, head string) (bool, error) {
	cmp, _, err := c.rest.Repositories.CompareCommits(ctx, Org, repo, base, head, &github.ListOptions{PerPage: 250})
	if err != nil {
		return false, fmt.Errorf("%s: compare %s...%s: %w", repo, base, head, err)
	}
	for _, commit := range cmp.Commits {
		if commit.GetAuthor().GetLogin() != BotLogin {
			return true, nil
		}
	}
	return false, nil
}

// What one call to create a tree carries. GitHub allows about 80 calls a minute and 500 an hour
// that write content, too few for a call per file in a large sync, and ends a call that takes over
// 10 seconds, so one call can't carry everything either.
const (
	treeFiles   = 100
	treeBytes   = 1_000_000
	inlineBytes = 100_000
)

// CreateTree writes changes on top of the tree base and returns the new tree. Text goes inside the
// calls that create it. A file that isn't text, is empty or is over 100 KB goes as a blob of its
// own first. In a dry run it returns "".
func (c *Client) CreateTree(ctx context.Context, repo, base string, changes []Change) (string, error) {
	if !c.write("%s: write %d changed files on top of tree %s", repo, len(changes), Short(base)) {
		return "", nil
	}
	tree, size := base, 0
	var entries []*github.TreeEntry
	send := func() error {
		if len(entries) == 0 {
			return nil
		}
		// Each call builds on the tree of the one before.
		t, _, err := c.rest.Git.CreateTree(ctx, Org, repo, tree, entries)
		if err != nil {
			return fmt.Errorf("%s: write tree: %w", repo, err)
		}
		tree, size, entries = t.GetSHA(), 0, nil
		return nil
	}
	for _, ch := range changes {
		entry := &github.TreeEntry{Path: new(ch.Path), Mode: new(ch.Mode), Type: new("blob")}
		inline := 0
		switch {
		case ch.Deleted:
		case len(ch.Content) > 0 && len(ch.Content) <= inlineBytes && isText(ch.Content):
			entry.Content = new(string(ch.Content))
			inline = len(ch.Content)
		default:
			blob, _, err := c.rest.Git.CreateBlob(ctx, Org, repo, github.Blob{
				Content:  base64.StdEncoding.EncodeToString(ch.Content),
				Encoding: new("base64"),
			})
			if err != nil {
				return "", fmt.Errorf("%s: write %s: %w", repo, ch.Path, err)
			}
			entry.SHA = blob.SHA
		}
		if len(entries) == treeFiles || size+inline > treeBytes {
			if err := send(); err != nil {
				return "", err
			}
		}
		entries = append(entries, entry)
		size += inline
	}
	if err := send(); err != nil {
		return "", err
	}
	return tree, nil
}

// isText reports whether content survives a trip through JSON: UTF-8, without the NUL byte that
// git tells binary files by.
func isText(content []byte) bool {
	return utf8.Valid(content) && !bytes.Contains(content, []byte{0})
}

// CreateCommit commits tree on top of parent. Leo signs it, since the API makes it.
func (c *Client) CreateCommit(ctx context.Context, repo, message, tree, parent string) (string, error) {
	subject, _, _ := strings.Cut(message, "\n")
	if !c.write("%s: commit %q on top of %s", repo, subject, Short(parent)) {
		return "", nil
	}
	commit, _, err := c.rest.Git.CreateCommit(ctx, Org, repo, github.Commit{
		Message: new(message),
		Tree:    &github.Tree{SHA: new(tree)},
		Parents: []*github.Commit{{SHA: new(parent)}},
	}, nil)
	if err != nil {
		return "", fmt.Errorf("%s: commit: %w", repo, err)
	}
	return commit.GetSHA(), nil
}

// ErrWorkflowRefused is what GitHub answers when a branch update would carry changes to
// .github/workflows/, which the App has no permission for.
var ErrWorkflowRefused = errors.New("refused: the update carries workflow changes, and Leo has no Workflows permission")

func (c *Client) CreateBranch(ctx context.Context, repo, branch, sha string) error {
	if !c.write("%s: create branch %s at %s", repo, branch, commitLabel(sha)) {
		return nil
	}
	_, _, err := c.rest.Git.CreateRef(ctx, Org, repo, github.CreateRef{Ref: "refs/heads/" + branch, SHA: sha})
	if err != nil {
		return fmt.Errorf("%s: create branch %s: %w", repo, branch, refusal(err))
	}
	return nil
}

func (c *Client) ForceBranch(ctx context.Context, repo, branch, sha string) error {
	if !c.write("%s: force %s to %s", repo, branch, commitLabel(sha)) {
		return nil
	}
	_, _, err := c.rest.Git.UpdateRef(ctx, Org, repo, "heads/"+branch, github.UpdateRef{SHA: sha, Force: new(true)})
	if err != nil {
		return fmt.Errorf("%s: force %s: %w", repo, branch, refusal(err))
	}
	return nil
}

func (c *Client) DeleteBranch(ctx context.Context, repo, branch string) error {
	if !c.write("%s: delete branch %s", repo, branch) {
		return nil
	}
	if _, err := c.rest.Git.DeleteRef(ctx, Org, repo, "heads/"+branch); err != nil {
		return fmt.Errorf("%s: delete branch %s: %w", repo, branch, err)
	}
	return nil
}

func refusal(err error) error {
	if isStatus(err, 403, 422) && strings.Contains(strings.ToLower(err.Error()), "workflow") {
		return fmt.Errorf("%w: %w", ErrWorkflowRefused, err)
	}
	return err
}

// commitLabel names a commit that a dry run only pretended to make.
func commitLabel(sha string) string {
	if sha == "" {
		return "the new commit"
	}
	return Short(sha)
}

func Short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// FileAt returns the content of the file at path in ref, and false if there's none.
func (c *Client) FileAt(ctx context.Context, repo, ref, path string) ([]byte, bool, error) {
	file, _, _, err := c.rest.Repositories.GetContents(ctx, Org, repo, path, &github.RepositoryContentGetOptions{Ref: ref})
	if isStatus(err, 404) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%s: read %s at %s: %w", repo, path, Short(ref), err)
	}
	if file == nil {
		return nil, false, fmt.Errorf("%s: %s at %s is a directory", repo, path, Short(ref))
	}
	// The contents API leaves out a file over 1 MB, so its blob is read instead.
	if file.GetEncoding() == "none" {
		data, err := c.Blob(ctx, repo, file.GetSHA())
		return data, err == nil, err
	}
	content, err := file.GetContent()
	if err != nil {
		return nil, false, fmt.Errorf("%s: decode %s at %s: %w", repo, path, Short(ref), err)
	}
	return []byte(content), true, nil
}
