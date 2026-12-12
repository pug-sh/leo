package compat

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/pug-sh/leo/internal/config"
	"github.com/pug-sh/leo/internal/gh"
)

// ServerRepo is pug's repo, whose release tags are the server releases.
const ServerRepo = "pug"

const (
	// protocolFile, at the root of pug and of an SDK, says which packages a release serves or
	// calls.
	protocolFile = "protocol.json"
	// protocolFormat is the only protocol.json format this leo reads.
	protocolFormat = 1
)

// Collector reads the compatibility data from GitHub and the registries.
type Collector struct {
	gh  *gh.Client
	cfg *config.Config
	src *sources
	// builtFroms holds builtFrom's answers by proto commit, for one collection.
	builtFroms map[string]*BuiltFrom
	// shippedSince is the first server, in version order, that shipped since the data that a
	// collection starts from, or "" if none did. A first server after it may be wrong now.
	shippedSince string
}

func New(c *gh.Client, cfg *config.Config, ep Endpoints) *Collector {
	return &Collector{gh: c, cfg: cfg, src: newSources(ep)}
}

// packageName is a proto package as protocol.json names it, such as sdk.events.v1.
var packageName = regexp.MustCompile(`^(sdk|shared)\.[a-z]+\.v[0-9]+$`)

// Collect reads the data again on top of prev, the data as the docs have it: each SDK's
// before_protocol from leo.yaml, checked before anything is read, then pug's releases, then the
// SDKs' (whose first servers depend on pug's).
func (c *Collector) Collect(ctx context.Context, prev *Data) (*Data, error) {
	before, err := c.beforeProtocol()
	if err != nil {
		return nil, err
	}
	c.builtFroms = nil // its answers hold for one list of servers
	servers, err := c.servers(ctx, prev.Servers)
	if err != nil {
		return nil, err
	}
	c.shippedSince = newlyShipped(prev.Servers, servers)
	sdks, err := c.sdks(ctx, prev.SDKs, servers)
	if err != nil {
		return nil, err
	}
	return &Data{Format: Format, BeforeProtocol: before, SDKs: sdks, Servers: servers}, nil
}

// newlyShipped returns the first server of now, which is in version order, that prev doesn't have
// as shipped, or "" if there's none.
func newlyShipped(prev, now []Server) string {
	was := make(map[string]bool, len(prev))
	for _, s := range prev {
		was[s.Version] = s.Shipped
	}
	for _, s := range now {
		if s.Shipped && !was[s.Version] {
			return s.Version
		}
	}
	return ""
}

func (c *Collector) beforeProtocol() (map[string][]string, error) {
	before := map[string][]string{}
	for _, repo := range slices.Sorted(maps.Keys(c.cfg.Repos)) {
		packages := c.cfg.Repos[repo].BeforeProtocol
		for _, p := range packages {
			if !packageName.MatchString(p) {
				return nil, fmt.Errorf("leo.yaml: %s: before_protocol lists %q, which isn't a package like sdk.events.v1", repo, p)
			}
		}
		if len(packages) > 0 {
			before[repo] = slices.Clone(packages)
		}
	}
	return before, nil
}

// protocol returns the protocol.json at the root of repo at ref, compacted, or nil if there's
// none. One that isn't JSON, or has a format this leo doesn't read, is an error: storing it would
// put on the page what the page can't read.
func (c *Collector) protocol(ctx context.Context, repo, ref string) (jsontext.Value, error) {
	data, ok, err := c.gh.FileAt(ctx, repo, ref, protocolFile)
	if err != nil || !ok {
		return nil, err
	}
	var head struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("%s: %s at %s: %w", repo, protocolFile, ref, err)
	}
	if head.Format != protocolFormat {
		return nil, fmt.Errorf("%s: %s at %s has format %d, and this leo reads only format %d", repo, protocolFile, ref, head.Format, protocolFormat)
	}
	compact := jsontext.Value(data)
	if err := compact.Compact(); err != nil {
		return nil, fmt.Errorf("%s: %s at %s: %w", repo, protocolFile, ref, err)
	}
	return compact, nil
}
