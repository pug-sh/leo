package gh

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/google/go-github/v93/github"
)

// GitHub sends an artifact's zip from storage elsewhere, and Leo's token is for GitHub alone.
func TestDownloadArtifactKeepsTheTokenFromStorage(t *testing.T) {
	var mu sync.Mutex
	var stored []string
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		stored = append(stored, r.Header.Get("Authorization"))
		mu.Unlock()
		io.WriteString(w, "zip")
	}))
	defer storage.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("GitHub got Authorization %q", got)
		}
		http.Redirect(w, r, storage.URL+"/artifact.zip", http.StatusFound)
	}))
	defer api.Close()

	base := api.URL + "/"
	hc := &http.Client{Transport: bearer{token: "secret", base: http.DefaultTransport}}
	rest, err := github.NewClient(github.WithHTTPClient(hc), github.WithURLs(&base, &base))
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(rest, nil, false, io.Discard)
	if data, err := c.DownloadArtifact(context.Background(), "sdk-go", 1, 10); err != nil || string(data) != "zip" {
		t.Fatalf("DownloadArtifact = %q, %v", data, err)
	}
	if !slices.Equal(stored, []string{""}) {
		t.Errorf("storage got Authorization %q", stored)
	}
}
