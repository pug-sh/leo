// Package config reads leo.yaml, which holds per-repo overrides.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	// Compatibility says where leo docs keeps the SDK compatibility data. Without it, leo docs
	// collects none.
	Compatibility *Compatibility  `yaml:"compatibility"`
	Repos         map[string]Repo `yaml:"repos"`
}

// Compatibility is where the SDK compatibility data lives in pug-sh/docs.
type Compatibility struct {
	File string `yaml:"file"`
}

type Repo struct {
	// Unshipped lists paths that don't reach users, on top of .github/ and, in pug-sdk repos,
	// lockfiles.
	Unshipped []string `yaml:"unshipped"`
	// Codegen sets what a proto sync's codegen job does differently for the SDK.
	Codegen Codegen `yaml:"codegen"`
	// SkipProtos leaves the SDK out of proto syncs, for while a branch of its own carries one, or
	// for an SDK whose pin follows another SDK's rather than pug's main.
	SkipProtos bool `yaml:"skip_protos"`
	// SkipUnpublished turns off leo release's reminder to publish a GitHub release for the repo's
	// highest release tag, for a repo that doesn't publish one per tag.
	SkipUnpublished bool `yaml:"skip_unpublished"`
	// Install is how to install a release, with {version} where its version goes, for the
	// Install line of the draft release notes in leo release's reminder.
	Install string `yaml:"install"`
	// Docs lists the places in pug-sh/docs that name the repo's latest release, for leo docs.
	Docs []DocsPin `yaml:"docs"`
	// Registry is where people install the SDK's releases, for the compatibility data:
	// npm:<package>, maven:<group>:<artifact>, pub:<package>, gem:<gem> or crates:<crate>, or tags
	// when the git tag is the release.
	Registry string `yaml:"registry"`
	// BeforeProtocol lists the packages the SDK's releases from before its protocol.json call.
	// Only always-on packages a server serves belong in it, and it's frozen: a release that calls
	// a package the SDK never called before must carry protocol.json.
	BeforeProtocol []string `yaml:"before_protocol"`
}

// DocsPin is text in a file of pug-sh/docs that names a release: Pin, with {version} where the
// version goes.
type DocsPin struct {
	File string `yaml:"file"`
	Pin  string `yaml:"pin"`
}

// Placeholder marks where a version goes in an Install line or a DocsPin.
const Placeholder = "{version}"

type Codegen struct {
	// Buf, Bun, Node and Protoc are toolchain versions, where the SDK's CI differs from sync.yml's
	// defaults.
	Buf    string `yaml:"buf"`
	Bun    string `yaml:"bun"`
	Node   string `yaml:"node"`
	Protoc string `yaml:"protoc"`
	// Snapshots is a shell command that rewrites the files the SDK's CI checks the generated code
	// against, when its codegen target doesn't.
	Snapshots string `yaml:"snapshots"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

func Parse(data []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("leo.yaml: %w", err)
	}
	if err := cfg.check(); err != nil {
		return nil, fmt.Errorf("leo.yaml: %w", err)
	}
	return &cfg, nil
}

func (c *Config) check() error {
	var errs []error
	if c.Compatibility != nil && c.Compatibility.File == "" {
		errs = append(errs, errors.New("compatibility needs a file"))
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repos)) {
		r := c.Repos[name]
		if r.Install != "" && strings.Count(r.Install, Placeholder) != 1 {
			errs = append(errs, fmt.Errorf("%s: install needs %s once", name, Placeholder))
		}
		for _, d := range r.Docs {
			if d.File == "" || strings.Count(d.Pin, Placeholder) != 1 {
				errs = append(errs, fmt.Errorf("%s: each docs entry needs a file, and a pin with %s once", name, Placeholder))
			}
		}
		if r.Registry != "" && !validRegistry(r.Registry) {
			errs = append(errs, fmt.Errorf("%s: registry %q isn't npm:<package>, maven:<group>:<artifact>, pub:<package>, gem:<gem>, crates:<crate> or tags", name, r.Registry))
		}
	}
	return errors.Join(errs...)
}

// registryParts is how many parts, after its kind, each registry names.
var registryParts = map[string]int{"npm": 1, "gem": 1, "pub": 1, "maven": 2, "crates": 1}

func validRegistry(registry string) bool {
	if registry == "tags" {
		return true
	}
	kind, name, _ := strings.Cut(registry, ":")
	parts := strings.Split(name, ":")
	return len(parts) == registryParts[kind] && !slices.Contains(parts, "")
}

func (c *Config) Repo(name string) Repo {
	if c == nil {
		return Repo{}
	}
	return c.Repos[name]
}
