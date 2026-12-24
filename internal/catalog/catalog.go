// Package catalog reads the app catalog out of the artifact that Flux's
// source-controller has already fetched from git.
package catalog

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"sigs.k8s.io/yaml"
)

const (
	maxArchive  = 64 << 20  // compressed artifact
	maxUnpacked = 256 << 20 // everything read while scanning the archive
	maxFile     = 1 << 20   // a single catalog file
)

var (
	idPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,38}[a-z0-9])?$`)
	// Each app owns the namespace named after it, so these can never be apps.
	reserved = []string{"default", "flux-system", "dougie-kube"}
)

type Link struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// App is one catalog entry.
type App struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Icon        string `json:"icon,omitempty"`
	Links       []Link `json:"links,omitempty"`
	// Defaults is the raw values.yaml from the app's default ConfigMap.
	Defaults string `json:"-"`
}

// ValidID reports whether id may be used as an app id and namespace name.
func ValidID(id string) bool {
	return idPattern.MatchString(id) && !slices.Contains(reserved, id) && !strings.HasPrefix(id, "kube-")
}

// Unpack verifies a gzipped tarball against digest ("sha256:<hex>") and returns
// the files below root, keyed by their path relative to it. Nothing is written
// to disk, so archive paths cannot escape anywhere.
func Unpack(r io.Reader, digest, root string) (map[string][]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxArchive+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxArchive {
		return nil, errors.New("artifact is too large")
	}
	sum := sha256.Sum256(raw)
	if got := "sha256:" + hex.EncodeToString(sum[:]); got != digest {
		return nil, fmt.Errorf("artifact digest is %s, expected %s", got, digest)
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	limited := &io.LimitedReader{R: gz, N: maxUnpacked}
	tr := tar.NewReader(limited)
	prefix := path.Clean(root) + "/"
	files := map[string][]byte{}
	for {
		h, err := tr.Next()
		if limited.N <= 0 {
			return nil, errors.New("unpacked artifact is too large")
		}
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		rel, ok := strings.CutPrefix(path.Clean(h.Name), prefix)
		if !ok || h.Typeflag != tar.TypeReg {
			continue
		}
		if h.Size > maxFile {
			return nil, fmt.Errorf("%s is too large", h.Name)
		}
		if files[rel], err = io.ReadAll(tr); err != nil {
			return nil, err
		}
	}
}

// Parse builds the app list from unpacked files. A broken app is left out and
// reported in the error, so it cannot hide the rest of the catalog.
func Parse(files map[string][]byte) ([]App, error) {
	var apps []App
	var errs []error
	for name, data := range files {
		id, file, _ := strings.Cut(name, "/")
		if file != "app.yaml" {
			continue
		}
		app, err := parseApp(id, data, files[id+"/defaults.yaml"])
		if err != nil {
			errs = append(errs, fmt.Errorf("app %s: %w", id, err))
			continue
		}
		apps = append(apps, app)
	}
	slices.SortFunc(apps, func(a, b App) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return apps, errors.Join(errs...)
}

func parseApp(id string, meta, defaults []byte) (App, error) {
	var app App
	if !ValidID(id) {
		return app, errors.New("directory name is not usable as a namespace")
	}
	if err := yaml.UnmarshalStrict(meta, &app); err != nil {
		return app, fmt.Errorf("app.yaml: %w", err)
	}
	app.ID = id
	if app.Name == "" {
		return app, errors.New("app.yaml: name is required")
	}
	for _, l := range app.Links {
		if !isHTTP(l.URL) {
			return app, fmt.Errorf("app.yaml: link %q must be an http(s) URL", l.Name)
		}
	}
	if app.Icon != "" && !isHTTP(app.Icon) {
		return app, errors.New("app.yaml: icon must be an http(s) URL")
	}
	var cm struct {
		Data map[string]string `json:"data"`
	}
	if err := yaml.Unmarshal(defaults, &cm); err != nil {
		return app, fmt.Errorf("defaults.yaml: %w", err)
	}
	values, ok := cm.Data["values.yaml"]
	if !ok {
		return app, errors.New("defaults.yaml: ConfigMap with a values.yaml key is required")
	}
	app.Defaults = values
	return app, nil
}

func isHTTP(u string) bool {
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")
}

// Store holds the most recent good catalog.
type Store struct {
	root   string
	client *http.Client

	mu       sync.RWMutex
	apps     []App
	digest   string
	revision string
	problem  string
}

func NewStore(root string) *Store {
	// Network policies can silently drop a new pod's first connections, so give
	// up on connecting early and let the caller retry.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 3 * time.Second}).DialContext
	return &Store{root: root, client: &http.Client{Timeout: 30 * time.Second, Transport: transport}}
}

// Refresh loads the artifact unless it is already loaded. When the artifact
// cannot be read, the previous catalog stays available. It reports whether
// anything visible to users changed.
func (s *Store) Refresh(ctx context.Context, url, digest, revision string) (bool, error) {
	s.mu.RLock()
	current := s.digest == digest
	s.mu.RUnlock()
	if current {
		return false, nil
	}
	apps, partial, err := s.fetch(ctx, url, digest)
	if err != nil {
		return s.SetProblem("Could not load the catalog: " + err.Error()), err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apps, s.digest, s.revision, s.problem = apps, digest, revision, ""
	if partial != nil {
		s.problem = partial.Error()
	}
	return true, partial
}

func (s *Store) fetch(ctx context.Context, url, digest string) (apps []App, partial, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("source-controller returned %s", res.Status)
	}
	files, err := Unpack(res.Body, digest, s.root)
	if err != nil {
		return nil, nil, err
	}
	apps, partial = Parse(files)
	if len(apps) == 0 {
		return nil, nil, errors.Join(fmt.Errorf("no apps found in %s", s.root), partial)
	}
	return apps, partial, nil
}

// SetProblem records why the catalog may be missing or stale and reports
// whether the message is new.
func (s *Store) SetProblem(msg string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.problem != msg
	s.problem = msg
	return changed
}

// List returns the apps, the git revision they came from and any problem.
func (s *Store) List() (apps []App, revision, problem string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.apps), s.revision, s.problem
}

func (s *Store) Get(id string) (App, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i := slices.IndexFunc(s.apps, func(a App) bool { return a.ID == id })
	if i < 0 {
		return App{}, false
	}
	return s.apps[i], true
}
