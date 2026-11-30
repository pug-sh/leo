package syncpr

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/git/gittest"
)

func TestApplyRefusesSubmodules(t *testing.T) {
	const at = "2026-11-30T00:00:00Z"
	for _, tt := range []struct {
		name   string
		change func(r *gittest.Repo)
	}{
		{"a new submodule", func(r *gittest.Repo) {
			r.Git(at, "update-index", "--add", "--cacheinfo", "160000,1234567890123456789012345678901234567890,lib")
		}},
		// git cat-file reads a blob whatever the mode, so only Apply's own check stops this one.
		{"a submodule at a blob's id", func(r *gittest.Repo) {
			r.Git(at, "update-index", "--add", "--cacheinfo", "160000,"+r.Git(at, "rev-parse", "HEAD:Makefile")+",lib")
		}},
		{"a removed submodule", func(r *gittest.Repo) {
			r.Git(at, "update-index", "--add", "--cacheinfo", "160000,1234567890123456789012345678901234567890,lib")
			r.Git(at, "commit", "--quiet", "-m", "Add lib")
			r.Git(at, "rm", "--cached", "--quiet", "lib")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			r := gittest.Init(t, filepath.Join(root, "repo"))
			r.WriteFile("Makefile", "x\n")
			r.Commit(at, "Start")
			tt.change(r)
			patch := filepath.Join(root, "changes.patch")
			r.Git(at, "diff", "--cached", "--binary", "--output="+patch)
			r.Git(at, "reset", "--quiet", "--hard")
			_, err := Apply(context.Background(), r.Dir, patch, func(gh.Change) error { return nil })
			if err == nil || !strings.Contains(err.Error(), "the diff changes the submodule lib") {
				t.Errorf("Apply = %v", err)
			}
		})
	}
}
