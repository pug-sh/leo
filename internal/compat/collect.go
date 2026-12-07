package compat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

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
}

func New(c *gh.Client, cfg *config.Config, ep Endpoints) *Collector {
	return &Collector{gh: c, cfg: cfg, src: newSources(ep)}
}

// protocol returns the protocol.json at the root of repo at ref, compacted, or nil if there's
// none. One that isn't JSON, or has a format this leo doesn't read, is an error: storing it would
// put on the page what the page can't read.
func (c *Collector) protocol(ctx context.Context, repo, ref string) (json.RawMessage, error) {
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
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return nil, fmt.Errorf("%s: %s at %s: %w", repo, protocolFile, ref, err)
	}
	return compact.Bytes(), nil
}
