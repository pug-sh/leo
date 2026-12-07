package gh_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/pug-sh/leo/internal/gh"
	"github.com/pug-sh/leo/internal/gh/ghtest"
)

const (
	commitA = "1111111111111111111111111111111111111111"
	commitB = "2222222222222222222222222222222222222222"
)

// tagLines renders tags one per line, times in UTC, so a whole list compares at once.
func tagLines(tags []gh.Tag) []string {
	lines := make([]string, len(tags))
	for i, tag := range tags {
		lines[i] = fmt.Sprintf("%s %s %s", tag.Name, tag.Commit, tag.Time.UTC().Format(time.RFC3339))
	}
	return lines
}

func TestTagsReadsAnnotatedAndLightweight(t *testing.T) {
	s := ghtest.New(t)
	// The annotated tag was made 20 minutes after its commit, and GitHub gives its date with the
	// tagger's offset.
	s.GraphQL("refs(refPrefix", map[string]string{"name": "pug"}, `{"repository": {"refs": {"nodes": [
	  {"name": "v0.0.65", "target": {"__typename": "Tag", "tagger": {"date": "2026-11-25T20:50:00+05:30"},
	    "target": {"oid": "`+commitA+`", "committedDate": "2026-11-25T15:00:00Z"}}},
	  {"name": "v0.0.66", "target": {"__typename": "Commit", "oid": "`+commitB+`", "committedDate": "2026-11-26T08:40:00Z"}}
	], "pageInfo": {"hasNextPage": false, "endCursor": "c0"}}}}`)
	c, _ := s.Client(true)

	tags, err := c.Tags(context.Background(), "pug")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"v0.0.65 " + commitA + " 2026-11-25T15:20:00Z",
		"v0.0.66 " + commitB + " 2026-11-26T08:40:00Z",
	}
	if got := tagLines(tags); !slices.Equal(got, want) {
		t.Errorf("Tags = %q, want %q", got, want)
	}
}

func TestTagsFollowsPages(t *testing.T) {
	s := ghtest.New(t)
	s.GraphQL("refs(refPrefix", map[string]string{"cursor": "c1"}, `{"repository": {"refs": {"nodes": [
	  {"name": "v0.0.2", "target": {"__typename": "Commit", "oid": "`+commitB+`", "committedDate": "2026-07-06T06:30:00Z"}}
	], "pageInfo": {"hasNextPage": false, "endCursor": "c2"}}}}`)
	s.GraphQL("refs(refPrefix", nil, `{"repository": {"refs": {"nodes": [
	  {"name": "v0.0.1", "target": {"__typename": "Commit", "oid": "`+commitA+`", "committedDate": "2026-07-06T06:19:00Z"}}
	], "pageInfo": {"hasNextPage": true, "endCursor": "c1"}}}}`)
	c, _ := s.Client(true)

	tags, err := c.Tags(context.Background(), "pug")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"v0.0.1 " + commitA + " 2026-07-06T06:19:00Z",
		"v0.0.2 " + commitB + " 2026-07-06T06:30:00Z",
	}
	if got := tagLines(tags); !slices.Equal(got, want) {
		t.Errorf("Tags = %q, want %q", got, want)
	}
}

func TestTagsFailsOnError(t *testing.T) {
	s := ghtest.New(t)
	s.GraphQLError("refs(refPrefix", "something went wrong")
	c, _ := s.Client(true)

	if tags, err := c.Tags(context.Background(), "pug"); err == nil {
		t.Errorf("Tags when GitHub answers an error = %q, nil", tagLines(tags))
	}
}
