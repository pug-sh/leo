package compat

import (
	"context"
	"io"
	"os"
	"testing"

	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh"
)

// TestCollectAgainstGitHub collects the real data, writes it to the file LEO_LIVE_COMPAT names
// and checks it against facts verified on 2026-12-08. It runs only when LEO_LIVE_COMPAT is set,
// reading GitHub with the token in GH_TOKEN. A first server moves only when a server before it
// ships, and every server up to 0.0.69 has, so each known proto commit's is checked exactly.
// Every count is a floor, since a new release only raises the real numbers: a count below it
// means the collection lost data.
func TestCollectAgainstGitHub(t *testing.T) {
	out := os.Getenv("LEO_LIVE_COMPAT")
	if out == "" {
		t.Skip("set LEO_LIVE_COMPAT to the file to write, and GH_TOKEN, to collect from GitHub")
	}
	client, err := gh.New(os.Getenv("GH_TOKEN"), true, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load("../../leo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, err := New(client, cfg, Production).Collect(context.Background(), &Data{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		t.Fatal(err)
	}

	firsts := map[string]string{} // by proto commit, its first server and how it was found
	versions, published, tagged := 0, 0, 0
	for _, releases := range d.SDKs {
		for _, r := range releases {
			versions++
			if r.Published {
				published++
			}
			if r.Tagged {
				tagged++
			}
			if b := r.BuiltFrom; b != nil {
				firsts[b.ProtoCommit] = b.FirstServer + " " + b.How
			}
		}
	}
	want := map[string]string{
		"432c927edc274179ad23f1498a6ad20d": "0.0.65 source",
		"4b577f9e36044955bed2bb8cf15ec0c3": "0.0.66 source",
		"c78730668928485697067836bcbc4a1b": "0.0.60 source",
		"8b5d0680b10c4693b4d9d15d3dbfc663": "0.0.31 source",
		"35d2a94a2a654a45a773e9184e3f6324": "0.0.48 source",
		"4f07eb37ba8443a398ec5f1f6403827e": "0.0.56 source",
		"739d784162d649a3be748db76d3fafd8": "0.0.2 time",
		"1707192ba6e5470cbdf5e2ab382d08f5": "0.0.7 time",
	}
	for commit, w := range want {
		if got := firsts[commit]; got != w {
			t.Errorf("proto commit %s: first server and how = %q, want %q", commit, got, w)
		}
	}
	if versions < 58 || published < 57 || tagged < 56 {
		t.Errorf("SDK versions = %d, %d published, %d tagged; want at least 58, 57 and 56", versions, published, tagged)
	}
	flutter := map[string]Release{}
	for _, r := range d.SDKs["sdk-flutter"] {
		flutter[r.Version] = r
	}
	// 0.1.0 wasn't on pub.dev yet on 2026-12-08, but it may be by now: only its tag is a fact.
	if r := flutter["0.1.0"]; !r.Tagged {
		t.Errorf("sdk-flutter 0.1.0 = %+v, want tagged", r)
	}
	for _, v := range []string{"0.0.1", "0.0.2"} {
		if r := flutter[v]; r.Tagged || !r.Published {
			t.Errorf("sdk-flutter %s = %+v, want untagged and published", v, r)
		}
	}
	if n := len(d.SDKs["sdk-go"]); n < 3 {
		t.Errorf("sdk-go has %d releases, want at least 3", n)
	}
	for _, s := range d.Servers {
		if compareVersions(s.Version, "0.0.69") <= 0 && !s.Shipped {
			t.Errorf("pug v%s isn't shipped", s.Version)
		}
	}
}
