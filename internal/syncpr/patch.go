package syncpr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/git"
)

// Apply stages a job's diff in dir, a checkout of the commit the job ran on, and returns what it
// changes. The job that made the diff could be made to write anything, so vet sees each change,
// before Apply reads its content, and refuses what the sync never changes. Apply refuses
// submodules itself, since gh.Client.CreateTree writes every entry as a blob.
func Apply(ctx context.Context, dir, patch string, vet func(gh.Change) error) ([]gh.Change, error) {
	info, err := os.Stat(patch)
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 {
		return nil, nil
	}
	abs, err := filepath.Abs(patch)
	if err != nil {
		return nil, err
	}
	if _, err := git.Run(ctx, dir, "apply", "--index", abs); err != nil {
		return nil, err
	}
	out, err := git.Run(ctx, dir, "diff", "--cached", "--raw", "--no-renames", "--no-abbrev", "-z")
	if err != nil {
		return nil, err
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	var changes []gh.Change
	for i := 0; i+1 < len(fields); i += 2 {
		meta, path := strings.Fields(strings.TrimPrefix(fields[i], ":")), fields[i+1]
		if len(meta) != 5 {
			return nil, fmt.Errorf("git diff --raw: malformed %q", fields[i])
		}
		oldMode, newMode, newSHA, status := meta[0], meta[1], meta[3], meta[4]
		if oldMode == "160000" || newMode == "160000" {
			return nil, fmt.Errorf("the diff changes the submodule %s", path)
		}
		var ch gh.Change
		switch status {
		case "D":
			ch = gh.Change{Path: path, Mode: oldMode, Deleted: true}
		case "A", "M", "T":
			ch = gh.Change{Path: path, Mode: newMode}
		default:
			return nil, fmt.Errorf("git diff --raw: unexpected status %s for %s", status, path)
		}
		if err := vet(ch); err != nil {
			return nil, err
		}
		if !ch.Deleted {
			if ch.Content, err = git.Run(ctx, dir, "cat-file", "blob", newSHA); err != nil {
				return nil, err
			}
		}
		changes = append(changes, ch)
	}
	return changes, nil
}
