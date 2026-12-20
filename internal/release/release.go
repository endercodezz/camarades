// Package release reports the running version and checks GitHub Releases for a newer one.
package release

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed VERSION
var version string

//go:embed REPOSITORY
var repository string

// Interval between update checks.
const Interval = 24 * time.Hour

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// Version is the version of this build.
func Version() string { return strings.TrimSpace(version) }

// Repository returns the GitHub owner/name that publishes updates, or "" when invalid.
func Repository(override string) string {
	repo := strings.TrimSpace(override)
	if repo == "" {
		repo = strings.TrimSpace(repository)
	}
	if !repoPattern.MatchString(repo) {
		return ""
	}
	return repo
}

// Status is what the admin panel shows. Latest fields stay empty until a check succeeds.
type Status struct {
	Current    string     `json:"current"`
	Repository string     `json:"repository,omitempty"`
	Latest     string     `json:"latest,omitempty"`
	URL        string     `json:"url,omitempty"`
	Published  *time.Time `json:"published,omitempty"`
	Checked    *time.Time `json:"checked,omitempty"`
	Update     bool       `json:"update"`
}

// Checker polls the latest release of one repository.
type Checker struct {
	repo   string
	api    string
	client *http.Client
	status atomic.Pointer[Status]
}

// NewChecker returns a checker for repo. An empty repo disables checks but still reports the version.
func NewChecker(repo string) *Checker {
	c := &Checker{repo: repo, api: "https://api.github.com", client: &http.Client{Timeout: 15 * time.Second}}
	c.status.Store(&Status{Current: Version(), Repository: repo})
	return c
}

// Status returns the last known state. Safe on a nil checker.
func (c *Checker) Status() Status {
	if c == nil {
		return Status{Current: Version()}
	}
	return *c.status.Load()
}

// Run checks now and then every Interval until ctx ends.
func (c *Checker) Run(ctx context.Context) {
	if c.repo == "" {
		return
	}
	for {
		if err := c.Check(ctx); err != nil && ctx.Err() == nil {
			log.Print("update check failed: ", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(Interval):
		}
	}
}

type githubRelease struct {
	Tag        string    `json:"tag_name"`
	URL        string    `json:"html_url"`
	Published  time.Time `json:"published_at"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
}

// Check fetches the latest published release once.
func (c *Checker) Check(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+"/repos/"+c.repo+"/releases/latest", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "camarades/"+Version())
	res, err := c.client.Do(req)
	if err != nil {
		return errors.New("GitHub unreachable")
	}
	defer res.Body.Close()
	now := time.Now().UTC()
	next := c.Status()
	next.Checked = &now
	if res.StatusCode == http.StatusNotFound {
		// No published releases yet.
		next.Latest, next.URL, next.Published, next.Update = "", "", nil, false
		c.status.Store(&next)
		return nil
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub status %d", res.StatusCode)
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&rel); err != nil {
		return errors.New("invalid GitHub response")
	}
	if rel.Draft || rel.Prerelease || parse(rel.Tag) == nil {
		return errors.New("latest release has no version tag")
	}
	next.Latest = strings.TrimPrefix(rel.Tag, "v")
	next.URL = ""
	if strings.HasPrefix(rel.URL, "https://github.com/") {
		next.URL = rel.URL
	}
	next.Published = nil
	if !rel.Published.IsZero() {
		next.Published = &rel.Published
	}
	next.Update = Newer(rel.Tag, next.Current)
	c.status.Store(&next)
	return nil
}

// parse reads MAJOR.MINOR.PATCH with an optional leading v and -prerelease suffix.
// The fourth element is 1 for a final release and 0 for a prerelease.
func parse(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "+")
	core, pre, hasPre := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 || (hasPre && pre == "") {
		return nil
	}
	out := make([]int, 4)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" {
			return nil
		}
		out[i] = n
	}
	if !hasPre {
		out[3] = 1
	}
	return out
}

// Newer reports whether candidate is a later version than current. Unparsable versions are never newer.
func Newer(candidate, current string) bool {
	a, b := parse(candidate), parse(current)
	if a == nil || b == nil {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}
