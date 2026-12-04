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
