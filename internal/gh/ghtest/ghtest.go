// Package ghtest serves recorded GitHub API responses to a gh.Client.
package ghtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pug-sh/leo/internal/gh"
)

type Server struct {
	t       *testing.T
	srv     *httptest.Server
	mu      sync.Mutex
	rest    map[string][]restRoute
	graphql []graphqlRoute
}

type restRoute struct {
	query url.Values
	response
}

type response struct {
	status int
	body   string
	header http.Header
}

type graphqlRoute struct {
	match string
	vars  map[string]string
	data  string
	err   string
}

func New(t *testing.T) *Server {
	s := &Server{t: t, rest: map[string][]restRoute{}}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.srv.Close)
	return s
}

// REST answers method and path with status and body. A path without a query answers any query;
// one with a query answers only requests that have its parameters, ahead of one without.
func (s *Server) REST(method, path string, status int, body string) {
	s.add(method, path, response{status: status, body: body})
}

// Redirect answers GET path with a 302 to location, as GitHub answers an artifact's download.
func (s *Server) Redirect(path, location string) {
	s.add("GET", path, response{status: http.StatusFound, header: http.Header{"Location": {location}}})
}

// URL is the server's root, for a location that leads back to it.
func (s *Server) URL() string {
	return s.srv.URL
}

func (s *Server) add(method, path string, resp response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path, rawQuery, _ := strings.Cut(path, "?")
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		s.t.Fatalf("REST %s %s?%s: %v", method, path, rawQuery, err)
	}
	key := method + " " + path
	routes := slices.DeleteFunc(s.rest[key], func(r restRoute) bool { return r.query.Encode() == query.Encode() })
	s.rest[key] = append(routes, restRoute{query, resp})
}

func (s *Server) route(r *http.Request) (response, bool) {
	var best *restRoute
	routes := s.rest[r.Method+" "+r.URL.Path]
	for i := range routes {
		if hasParams(r.URL.Query(), routes[i].query) && (best == nil || len(routes[i].query) > len(best.query)) {
			best = &routes[i]
		}
	}
	if best == nil {
		return response{}, false
	}
	return best.response, true
}

func hasParams(got, want url.Values) bool {
	for k, v := range want {
		if !slices.Equal(got[k], v) {
			return false
		}
	}
	return true
}

// GraphQL answers the first query containing match whose variables include vars with data, the
// value of the response's data member.
func (s *Server) GraphQL(match string, vars map[string]string, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.graphql = append(s.graphql, graphqlRoute{match: match, vars: vars, data: data})
}

// GraphQLError answers the first query containing match with an error.
func (s *Server) GraphQLError(match, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.graphql = append(s.graphql, graphqlRoute{match: match, err: message})
}

// Client returns a client of the server and the buffer it logs to.
func (s *Server) Client(dryRun bool) (*gh.Client, *bytes.Buffer) {
	var out bytes.Buffer
	c, err := gh.NewForServer(s.srv.URL, dryRun, &out)
	if err != nil {
		s.t.Fatal(err)
	}
	return c, &out
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/graphql" {
		s.serveGraphQL(w, r)
		return
	}
	resp, ok := s.route(r)
	if !ok {
		s.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		return
	}
	for k, v := range resp.header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.status)
	io.WriteString(w, resp.body)
}

func (s *Server) serveGraphQL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.t.Errorf("decode GraphQL request: %v", err)
		return
	}
	for _, route := range s.graphql {
		if strings.Contains(req.Query, route.match) && varsMatch(req.Variables, route.vars) {
			if route.err != "" {
				json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"message": route.err}}})
				return
			}
			fmt.Fprintf(w, `{"data":%s}`, route.data)
			return
		}
	}
	s.t.Errorf("unexpected GraphQL query %s with %v", req.Query, req.Variables)
	io.WriteString(w, `{"errors":[{"message":"unexpected query"}]}`)
}

func varsMatch(got map[string]any, want map[string]string) bool {
	for k, v := range want {
		if fmt.Sprint(got[k]) != v {
			return false
		}
	}
	return true
}
