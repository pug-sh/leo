package config

import (
	"slices"
	"testing"
)

func TestLeoYAMLParses(t *testing.T) {
	cfg, err := Load("../../leo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Repo("sdk-ruby").Unshipped; !slices.Contains(got, "Gemfile") {
		t.Errorf("sdk-ruby unshipped = %v", got)
	}
	if !cfg.Repo("sdk-react-native").SkipProtos {
		t.Error("sdk-react-native's proto syncs aren't skipped")
	}
	if !cfg.Repo("pug").SkipUnpublished {
		t.Error("pug gets GitHub release reminders")
	}
	if got := cfg.Repo("no-such-repo"); got.Unshipped != nil {
		t.Errorf("unknown repo = %+v", got)
	}
}

func TestParseRejectsUnknownKeys(t *testing.T) {
	if _, err := Parse([]byte("repos:\n  pug:\n    unshiped: [docs/]\n")); err == nil {
		t.Error("a misspelled key parsed")
	}
}

func TestParseChecksPlaceholders(t *testing.T) {
	for _, yaml := range []string{
		"repos:\n  sdk-node:\n    install: npm install @pug-sh/node\n",
		"repos:\n  sdk-node:\n    install: npm install @pug-sh/node@{version}{version}\n",
		"repos:\n  sdk-node:\n    docs:\n      - file: a.mdx\n        pin: node\n",
		"repos:\n  sdk-node:\n    docs:\n      - pin: node@{version}\n",
	} {
		if _, err := Parse([]byte(yaml)); err == nil {
			t.Errorf("parsed %q", yaml)
		}
	}
}

func TestParseCompatibility(t *testing.T) {
	cfg, err := Parse([]byte(`compatibility:
  file: src/data/compatibility.json
repos:
  sdk-browser:
    registry: npm:@pug-sh/browser
    before_protocol: [sdk.events.v1]
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Compatibility == nil || cfg.Compatibility.File != "src/data/compatibility.json" {
		t.Errorf("compatibility = %+v, want file src/data/compatibility.json", cfg.Compatibility)
	}
	r := cfg.Repo("sdk-browser")
	if r.Registry != "npm:@pug-sh/browser" || !slices.Equal(r.BeforeProtocol, []string{"sdk.events.v1"}) {
		t.Errorf("sdk-browser registry %q, before_protocol %v", r.Registry, r.BeforeProtocol)
	}

	// Without the block, leo docs collects no compatibility data.
	cfg, err = Parse([]byte("repos:\n  sdk-go:\n    registry: tags\n"))
	if err != nil || cfg.Compatibility != nil {
		t.Errorf("a config without compatibility = %+v, %v; want nil", cfg.Compatibility, err)
	}
}

func TestParseRejectsUnknownCompatibilityKey(t *testing.T) {
	if _, err := Parse([]byte("compatibility:\n  path: x\n")); err == nil {
		t.Error("a misspelled compatibility key parsed")
	}
}

func TestParseChecksCompatibilityFile(t *testing.T) {
	if _, err := Parse([]byte("compatibility: {}\n")); err == nil {
		t.Error("a compatibility block without a file parsed")
	}
}

func TestRepoConfigHasCompatibility(t *testing.T) {
	cfg, err := Load("../../leo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Compatibility == nil || cfg.Compatibility.File != "src/data/compatibility.json" {
		t.Errorf("compatibility = %+v, want file src/data/compatibility.json", cfg.Compatibility)
	}
	sending := []string{"sdk.events.v1", "sdk.profiles.v1"}
	reads := []string{"sdk.events.v1", "sdk.profiles.v1", "shared.activity.v1", "shared.insights.v1", "shared.profiles.v1"}
	for _, tt := range []struct {
		repo           string
		registry       string
		beforeProtocol []string
	}{
		{"sdk-android", "maven:sh.pug:android", sending},
		{"sdk-browser", "npm:@pug-sh/browser", sending},
		{"sdk-crawlers", "npm:@pug-sh/crawlers", []string{"sdk.events.v1"}},
		{"sdk-flutter", "pub:pug_flutter", sending},
		{"sdk-go", "tags", reads},
		{"sdk-ios", "tags", sending},
		{"sdk-node", "npm:@pug-sh/node", reads},
		{"sdk-react-native", "npm:@pug-sh/react-native", sending},
		{"sdk-ruby", "gem:pug-sh", reads},
		{"sdk-rust", "crates:pug-sdk", reads},
	} {
		r := cfg.Repo(tt.repo)
		if r.Registry != tt.registry {
			t.Errorf("%s registry = %q, want %q", tt.repo, r.Registry, tt.registry)
		}
		if !slices.Equal(r.BeforeProtocol, tt.beforeProtocol) {
			t.Errorf("%s before_protocol = %v, want %v", tt.repo, r.BeforeProtocol, tt.beforeProtocol)
		}
	}
}

func TestParseChecksRegistry(t *testing.T) {
	// A registry leo can't read fails as leo.yaml loads, not as a run reads it: npm's root, for
	// one, answers with no versions, which would read as nothing published.
	for _, registry := range []string{"npm:", "npm", "gem:", "pub:", "cargo:pug", "Tags", "maven:sh.pug", "maven::android", "maven:sh.pug:", "maven:sh.pug:android:aar", "npm:@pug-sh/browser:x", "crates:", "crates:a:b"} {
		if _, err := Parse([]byte("repos:\n  sdk-x:\n    registry: \"" + registry + "\"\n")); err == nil {
			t.Errorf("registry %q parsed", registry)
		}
	}
	for _, registry := range []string{"tags", "npm:@pug-sh/browser", "gem:pug-sh", "pub:pug_flutter", "maven:sh.pug:android", "crates:pug-sdk"} {
		if _, err := Parse([]byte("repos:\n  sdk-x:\n    registry: \"" + registry + "\"\n")); err != nil {
			t.Errorf("registry %q: %v", registry, err)
		}
	}
}
