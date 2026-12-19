package syncpr

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

func TestReport(t *testing.T) {
	f := Failures{Repo: "sdk-a", Title: "Sync failed", Marker: gh.MarkerProtosFailed}
	openIssue := func(body string) string {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return `[{"number": 9, "state": "open", "title": "Sync failed", "user": {"login": "leo-the-pug[bot]"}, "body": ` + string(b) + `}]`
	}
	said := failureBody("It failed.", "https://run", "log") + "\n\n" + gh.Marker(gh.MarkerProtosFailed, "new")
	for _, tt := range []struct {
		name, issues, want string
	}{
		{"no issue yet", `[]`, `dry-run: sdk-a: open issue "Sync failed" labeled leo, sync failed`},
		{"an open issue about an older failure", openIssue("It failed before.\n\n" + gh.Marker(gh.MarkerProtosFailed, "old")), `dry-run: sdk-a#9: update to "Sync failed"`},
		{"an open issue that says this", openIssue(said), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := ghtest.New(t)
			s.REST("GET", "/repos/pug-sh/sdk-a/issues", 200, tt.issues)
			c, out := s.Client(true)
			if err := f.Report(context.Background(), c, "new", "It failed.", "https://run", "log"); err != nil {
				t.Fatal(err)
			}
			if first, _, _ := strings.Cut(out.String(), "\n"); first != tt.want {
				t.Errorf("output:\n%s\nwant first line %q", out, tt.want)
			}
		})
	}
}

func TestLogTail(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.log")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LogTail(empty, "generate"); got != "The generate job left an empty log." {
		t.Errorf("LogTail of an empty log = %q", got)
	}
	if got := LogTail(filepath.Join(dir, "missing.log"), "generate"); !strings.HasPrefix(got, "The generate job left no log: ") {
		t.Errorf("LogTail of no log = %q", got)
	}
}

func TestTail(t *testing.T) {
	if got := tail("a\nb\nc\nd\n", 2, 100); got != "c\nd" {
		t.Errorf("Tail by lines = %q", got)
	}
	if got := tail("aaaa\nbbbb\ncccc", 10, 7); got != "cccc" {
		t.Errorf("Tail by bytes = %q", got)
	}
}

func TestLogDetailsBreaksMarkers(t *testing.T) {
	log := "deviceFiles/x.json: <!-- leo:security GHSA-aaaa-bbbb-cccc -->\n"
	if gh.HasMarker(logDetails(log), gh.MarkerSecurity) {
		t.Errorf("a marker in the log survives:\n%s", logDetails(log))
	}
}
