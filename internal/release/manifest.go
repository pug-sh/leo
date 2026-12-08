package release

import (
	"context"
	"encoding/json/v2"
	"path"
	"reflect"

	"github.com/pug-sh/leo/internal/git"
)

// devOnly reports whether commit sha changed file, a package.json, in its devDependencies alone,
// which an SDK's users never install. Anything git or JSON can't settle counts as shipped.
func devOnly(ctx context.Context, dir, sha, file string) bool {
	if path.Base(file) != "package.json" {
		return false
	}
	before, ok := withoutDevDeps(ctx, dir, sha+"^1:"+file)
	if !ok {
		return false
	}
	after, ok := withoutDevDeps(ctx, dir, sha+":"+file)
	return ok && reflect.DeepEqual(before, after)
}

func withoutDevDeps(ctx context.Context, dir, object string) (map[string]any, bool) {
	out, err := git.Run(ctx, dir, "show", "--end-of-options", object)
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if json.Unmarshal(out, &m) != nil {
		return nil, false
	}
	delete(m, "devDependencies")
	return m, true
}
