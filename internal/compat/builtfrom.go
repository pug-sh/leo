package compat

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// commitSHA is a full git commit id.
var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// builtFrom says which pug commit the protos of Buf commit protoCommit came from, and the first
// shipped server that has them. It asks once per commit in a collection: servers don't change
// within one.
//
// Buf links most commits to the pug commit they were pushed from. Then the first server is the
// first shipped one, in version order, whose tag contains that commit. Each is asked, even one
// tagged before the commit was made: git doesn't keep a commit's date after its parent's, so a
// date can't rule a tag out. A commit pushed without a link is placed by time instead: the first
// shipped server tagged at or after it.
func (c *Collector) builtFrom(ctx context.Context, protoCommit string, servers []Server) (*BuiltFrom, error) {
	if b, ok := c.builtFroms[protoCommit]; ok {
		answer := *b
		return &answer, nil
	}
	commit, err := c.src.bsrCommit(ctx, protoCommit)
	if err != nil {
		return nil, err
	}
	servers = slices.SortedFunc(slices.Values(servers), func(a, b Server) int { return compareVersions(a.Version, b.Version) })
	b := &BuiltFrom{ProtoCommit: protoCommit}
	if commit.SourceControlURL == "" {
		b.How = "time"
		for _, s := range servers {
			if s.Shipped && !s.Time.Before(commit.CreateTime) {
				b.FirstServer = s.Version
				break
			}
		}
	} else {
		pug := commit.SourceControlURL[strings.LastIndex(commit.SourceControlURL, "/")+1:]
		if !commitSHA.MatchString(pug) {
			return nil, fmt.Errorf("Buf commit %s: its source %s doesn't name a commit", protoCommit, commit.SourceControlURL)
		}
		b.PugCommit, b.How = pug, "source"
		for _, s := range servers {
			// A server whose tag is gone can't be compared, so nothing shows it has the commit.
			if !s.Shipped || s.tag == "" {
				continue
			}
			has, err := c.gh.OnBranch(ctx, ServerRepo, pug, s.tag)
			if err != nil {
				return nil, err
			}
			if has {
				b.FirstServer = s.Version
				break
			}
		}
	}
	if c.builtFroms == nil {
		c.builtFroms = map[string]*BuiltFrom{}
	}
	c.builtFroms[protoCommit] = b
	answer := *b
	return &answer, nil
}
