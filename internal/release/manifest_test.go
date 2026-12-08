package release

import (
	"context"
	"testing"

	"github.com/pug-sh/leo/internal/git/gittest"
)

func TestDevOnly(t *testing.T) {
	f := gittest.Init(t, t.TempDir())
	commit := func(at, content string) string {
		f.WriteFile("package.json", content)
		return f.Commit(at, at)
	}
	added := commit("2026-11-01T00:00:00Z", `{"name": "x", "dependencies": {"a": "1"}, "devDependencies": {"b": "1"}}`)
	dev := commit("2026-11-02T00:00:00Z", `{
  "name": "x",
  "dependencies": {"a": "1"},
  "devDependencies": {"b": "2", "c": "1"}
}`)
	runtime := commit("2026-11-03T00:00:00Z", `{"name": "x", "dependencies": {"a": "2"}, "devDependencies": {"b": "2", "c": "1"}}`)
	broken := commit("2026-11-04T00:00:00Z", `{"name": "x",`)
	f.Commit("2026-11-05T00:00:00Z", "Add a.go", "a.go")
	other := f.Git("2026-11-05T00:00:00Z", "rev-parse", "HEAD")

	tests := []struct {
		name, sha, file string
		want            bool
	}{
		{"devDependencies only, reformatted", dev, "package.json", true},
		{"dependencies", runtime, "package.json", false},
		{"unparseable", broken, "package.json", false},
		{"root commit", added, "package.json", false},
		{"not a package.json", other, "a.go", false},
	}
	for _, tt := range tests {
		if got := devOnly(context.Background(), f.Dir, tt.sha, tt.file); got != tt.want {
			t.Errorf("%s: devOnly = %v, want %v", tt.name, got, tt.want)
		}
	}
}
