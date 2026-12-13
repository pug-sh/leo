package compat

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Endpoints are the base URLs the data is read from, besides GitHub: the SDKs' package
// registries, the container registry pug's images are pushed to, and the Buf Schema Registry.
type Endpoints struct {
	NPM, RubyGems, Pub, Maven, Crates, GHCR, BSR string
}

// Production is where the real registries answer. Each is read anonymously.
var Production = Endpoints{
	NPM:      "https://registry.npmjs.org",
	RubyGems: "https://rubygems.org",
	Pub:      "https://pub.dev",
	Maven:    "https://repo1.maven.org/maven2",
	Crates:   "https://crates.io",
	GHCR:     "https://ghcr.io",
	BSR:      "https://buf.build",
}

// serverImage is the image each pug release ships, on ghcr.io.
const serverImage = "pug-sh/pug-server"

// manifestTypes are the forms an image's manifest can take: a multi-platform index or list, or a
// single manifest. The registry answers 404 for a form the request doesn't accept.
var manifestTypes = []string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}

type sources struct {
	ep   Endpoints
	http *http.Client
	// waits are the pauses before each retry of a request whose fault may pass.
	waits []time.Duration
}

func newSources(ep Endpoints) *sources {
	return &sources{ep: ep, http: &http.Client{Timeout: 30 * time.Second}, waits: []time.Duration{2 * time.Second, 8 * time.Second}}
}

// Published is a release version a registry serves, and when it was published.
type Published struct {
	Version string
	Time    time.Time
}

// published lists the release versions registry serves, in version order, none for a package it
// doesn't have yet. registry is <kind>:<name>, as leo.yaml has it. Maven lists versions without
// times, so a version in timed, whose time leo has already, from its tag or an earlier run, is
// left without one rather than asked for it.
func (s *sources) published(ctx context.Context, registry string, timed map[string]bool) ([]Published, error) {
	kind, name, _ := strings.Cut(registry, ":")
	var (
		out []Published
		err error
	)
	switch kind {
	case "npm":
		out, err = s.npm(ctx, name)
	case "gem":
		out, err = s.gem(ctx, name)
	case "pub":
		out, err = s.pub(ctx, name)
	case "maven":
		out, err = s.maven(ctx, name, timed)
	case "crates":
		out, err = s.crates(ctx, name)
	default:
		return nil, fmt.Errorf("registry %s: unknown kind %q", registry, kind)
	}
	if err != nil {
		return nil, fmt.Errorf("registry %s: %w", registry, err)
	}
	slices.SortFunc(out, func(a, b Published) int { return compareVersions(a.Version, b.Version) })
	return out, nil
}

func (s *sources) npm(ctx context.Context, name string) ([]Published, error) {
	var doc struct {
		Versions map[string]jsontext.Value `json:"versions"`
		// Time has each version's publish time, beside keys that aren't all times.
		Time map[string]jsontext.Value `json:"time"`
	}
	if err := s.getJSON(ctx, s.ep.NPM+"/"+url.PathEscape(name), &doc); err != nil {
		return nil, unpublished(err)
	}
	var out []Published
	for v := range doc.Versions {
		version, ok := releaseVersion(v)
		if !ok {
			continue
		}
		var published time.Time
		if err := json.Unmarshal(doc.Time[v], &published); err != nil {
			return nil, fmt.Errorf("no publish time for %s: %w", v, err)
		}
		if published.IsZero() {
			return nil, fmt.Errorf("no publish time for %s", v)
		}
		out = append(out, Published{Version: version, Time: published})
	}
	return out, nil
}

func (s *sources) gem(ctx context.Context, name string) ([]Published, error) {
	var versions []struct {
		Number    string    `json:"number"`
		CreatedAt time.Time `json:"created_at"`
	}
	if err := s.getJSON(ctx, s.ep.RubyGems+"/api/v1/versions/"+url.PathEscape(name)+".json", &versions); err != nil {
		return nil, unpublished(err)
	}
	var out []Published
	for _, v := range versions {
		version, ok := releaseVersion(v.Number)
		if !ok {
			continue
		}
		if v.CreatedAt.IsZero() {
			return nil, fmt.Errorf("no publish time for %s", v.Number)
		}
		out = append(out, Published{Version: version, Time: v.CreatedAt})
	}
	return out, nil
}

func (s *sources) pub(ctx context.Context, name string) ([]Published, error) {
	var doc struct {
		Versions []struct {
			Version   string    `json:"version"`
			Published time.Time `json:"published"`
		} `json:"versions"`
	}
	if err := s.getJSON(ctx, s.ep.Pub+"/api/packages/"+url.PathEscape(name), &doc); err != nil {
		return nil, unpublished(err)
	}
	var out []Published
	for _, v := range doc.Versions {
		version, ok := releaseVersion(v.Version)
		if !ok {
			continue
		}
		if v.Published.IsZero() {
			return nil, fmt.Errorf("no publish time for %s", v.Version)
		}
		out = append(out, Published{Version: version, Time: v.Published})
	}
	return out, nil
}

// crates lists a crate's versions, page by page. Like RubyGems for a yanked gem, it leaves out a
// yanked version, which cargo no longer resolves to.
func (s *sources) crates(ctx context.Context, name string) ([]Published, error) {
	base := s.ep.Crates + "/api/v1/crates/" + url.PathEscape(name) + "/versions"
	page := "?per_page=100"
	var out []Published
	for page != "" {
		var doc struct {
			Versions []struct {
				Num       string    `json:"num"`
				CreatedAt time.Time `json:"created_at"`
				Yanked    bool      `json:"yanked"`
			} `json:"versions"`
			Meta struct {
				NextPage string `json:"next_page"`
			} `json:"meta"`
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+page, nil)
		if err != nil {
			return nil, err
		}
		// crates.io answers 403 to a request whose User-Agent doesn't name its client.
		req.Header.Set("User-Agent", "leo (https://github.com/pug-sh/leo)")
		_, body, err := s.fetch(req)
		if err != nil {
			return nil, unpublished(err)
		}
		if err := json.Unmarshal(body, &doc); err != nil {
			return nil, fmt.Errorf("GET %s: %w", base+page, err)
		}
		for _, v := range doc.Versions {
			version, ok := releaseVersion(v.Num)
			if !ok || v.Yanked {
				continue
			}
			if v.CreatedAt.IsZero() {
				return nil, fmt.Errorf("no publish time for %s", v.Num)
			}
			out = append(out, Published{Version: version, Time: v.CreatedAt})
		}
		page = doc.Meta.NextPage
	}
	return out, nil
}

// maven lists the versions of <group>:<artifact>. Its metadata gives no times, so the time of a
// version not in timed is its pom's Last-Modified.
func (s *sources) maven(ctx context.Context, name string, timed map[string]bool) ([]Published, error) {
	group, artifact, ok := strings.Cut(name, ":")
	if !ok || group == "" || artifact == "" {
		return nil, errors.New("want maven:<group>:<artifact>")
	}
	base := s.ep.Maven + "/" + strings.ReplaceAll(group, ".", "/") + "/" + artifact
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/maven-metadata.xml", nil)
	if err != nil {
		return nil, err
	}
	_, body, err := s.fetch(req)
	if err != nil {
		return nil, unpublished(err)
	}
	var meta struct {
		Versions []string `xml:"versioning>versions>version"`
	}
	if err := xml.Unmarshal(body, &meta); err != nil {
		return nil, fmt.Errorf("maven-metadata.xml: %w", err)
	}
	var out []Published
	for _, v := range meta.Versions {
		version, ok := releaseVersion(v)
		if !ok {
			continue
		}
		p := Published{Version: version}
		if !timed[version] {
			if p.Time, err = s.lastModified(ctx, fmt.Sprintf("%s/%s/%s-%s.pom", base, v, artifact, v)); err != nil {
				return nil, err
			}
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *sources) lastModified(ctx context.Context, u string) (time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
	if err != nil {
		return time.Time{}, err
	}
	header, _, err := s.fetch(req)
	if err != nil {
		return time.Time{}, err
	}
	t, err := http.ParseTime(header.Get("Last-Modified"))
	if err != nil {
		return time.Time{}, fmt.Errorf("HEAD %s: Last-Modified: %w", u, err)
	}
	return t, nil
}

// imageExists reports whether ghcr.io has the server image of a pug release, through the
// registry API and an anonymous pull token.
func (s *sources) imageExists(ctx context.Context, version string) (bool, error) {
	var token struct {
		Token string `json:"token"`
	}
	scope := url.Values{"scope": {"repository:" + serverImage + ":pull"}}
	if err := s.getJSON(ctx, s.ep.GHCR+"/token?"+scope.Encode(), &token); err != nil {
		return false, fmt.Errorf("ghcr.io pull token: %w", err)
	}
	if token.Token == "" {
		return false, errors.New("ghcr.io pull token: the answer has none")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.ep.GHCR+"/v2/"+serverImage+"/manifests/"+url.PathEscape(version), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+token.Token)
	req.Header.Set("Accept", strings.Join(manifestTypes, ", "))
	resp, err := s.do(req)
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, fmt.Errorf("HEAD %s: %s", req.URL, resp.Status)
}

// bsrCommit is what the Buf Schema Registry says about a commit of a module.
type bsrCommit struct {
	CreateTime time.Time
	// SourceControlURL is the commit the module was pushed from, as a GitHub URL, or "" if the
	// push didn't name one.
	SourceControlURL string
}

// bsrCommit reads a module commit by its id, anonymously, over the registry's Connect API.
func (s *sources) bsrCommit(ctx context.Context, id string) (bsrCommit, error) {
	type ref struct {
		ID string `json:"id"`
	}
	payload, err := json.Marshal(struct {
		ResourceRefs []ref `json:"resourceRefs"`
	}{[]ref{{ID: id}}})
	if err != nil {
		return bsrCommit{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.ep.BSR+"/buf.registry.module.v1.CommitService/GetCommits", bytes.NewReader(payload))
	if err != nil {
		return bsrCommit{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	_, body, err := s.fetch(req)
	if err != nil {
		return bsrCommit{}, fmt.Errorf("Buf commit %s: %w", id, err)
	}
	var out struct {
		Commits []struct {
			CreateTime       time.Time `json:"createTime"`
			SourceControlURL string    `json:"sourceControlUrl"`
		} `json:"commits"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return bsrCommit{}, fmt.Errorf("Buf commit %s: %w", id, err)
	}
	if len(out.Commits) != 1 {
		return bsrCommit{}, fmt.Errorf("Buf commit %s: the answer has %d commits", id, len(out.Commits))
	}
	c := out.Commits[0]
	if c.CreateTime.IsZero() {
		return bsrCommit{}, fmt.Errorf("Buf commit %s: the answer has no createTime", id)
	}
	return bsrCommit{CreateTime: c.CreateTime.UTC(), SourceControlURL: c.SourceControlURL}, nil
}

func (s *sources) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	_, body, err := s.fetch(req)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("GET %s: %w", u, err)
	}
	return nil
}

// statusError is fetch's error for an answer other than 200.
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return e.msg }

// unpublished is err, except for the 404 that a registry answers when it lists the versions of a
// package it doesn't have: before an SDK's first release is published there, it has none.
func unpublished(err error) error {
	var e *statusError
	if errors.As(err, &e) && e.code == http.StatusNotFound {
		return nil
	}
	return err
}

// fetch sends req and reads the answer. Any status but 200 is a *statusError, which quotes the
// start of the body, where a registry says what went wrong.
func (s *sources) fetch(req *http.Request) (http.Header, []byte, error) {
	resp, err := s.do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("%s %s: %w", req.Method, req.URL, err)
	}
	if resp.StatusCode != http.StatusOK {
		said := strings.TrimSpace(string(body))
		if len(said) > 200 {
			said = said[:200]
		}
		return nil, nil, &statusError{code: resp.StatusCode, msg: fmt.Sprintf("%s %s: %s %s", req.Method, req.URL, resp.Status, said)}
	}
	return resp.Header, body, nil
}

// do sends req, and sends it again after each of s.waits while its fault may pass: the connection
// failed, short of a timeout, or the answer is a 429 or a 5xx. It returns the last answer.
func (s *sources) do(req *http.Request) (*http.Response, error) {
	for i := 0; ; i++ {
		resp, err := s.http.Do(req)
		if i == len(s.waits) || req.Context().Err() != nil || !passing(resp, err) {
			return resp, err
		}
		if resp != nil {
			resp.Body.Close()
		}
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(s.waits[i]):
		}
		again := req.Clone(req.Context())
		if req.GetBody != nil {
			if again.Body, err = req.GetBody(); err != nil {
				return nil, err
			}
		}
		req = again
	}
}

// passing reports whether a request's fault may pass if it's sent again.
func passing(resp *http.Response, err error) bool {
	if err != nil {
		// A timeout has waited long enough already.
		var e net.Error
		return !errors.As(err, &e) || !e.Timeout()
	}
	return resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
}
