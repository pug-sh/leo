package gh_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/pug-sh/leo/internal/gh/ghtest"
)

func TestOnBranch(t *testing.T) {
	for _, tt := range []struct {
		status string
		on     bool
	}{
		{"ahead", true},
		{"identical", true},
		{"behind", false},
		{"diverged", false},
	} {
		s := ghtest.New(t)
		s.REST("GET", "/repos/pug-sh/pug/compare/abc...main", 200, fmt.Sprintf(`{"status": %q}`, tt.status))
		c, _ := s.Client(true)
		if on, err := c.OnBranch(context.Background(), "pug", "abc", "main"); err != nil || on != tt.on {
			t.Errorf("OnBranch when main is %s = %v, %v; want %v", tt.status, on, err, tt.on)
		}
	}

	s := ghtest.New(t)
	s.REST("GET", "/repos/pug-sh/pug/compare/abc...main", 404, `{"message": "Not Found"}`)
	c, _ := s.Client(true)
	if on, err := c.OnBranch(context.Background(), "pug", "abc", "main"); err == nil {
		t.Errorf("OnBranch of a commit GitHub doesn't know = %v, nil", on)
	}
}
