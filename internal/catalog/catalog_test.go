package catalog

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const defaults = "data:\n  values.yaml: |\n    a: 1\n"

func archive(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes(), fmt.Sprintf("sha256:%x", sha256.Sum256(buf.Bytes()))
}

func TestUnpack(t *testing.T) {
	raw, digest := archive(t, map[string]string{
		"./catalog/apps/a/app.yaml":           "name: A",
		"catalog/apps/../../../etc/passwd":    "evil",
		"catalog/apps/a/../../../outside.txt": "evil",
		"README.md":                           "ignored",
	})
	files, err := Unpack(bytes.NewReader(raw), digest, "catalog/apps")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || string(files["a/app.yaml"]) != "name: A" {
		t.Fatalf("unexpected files: %q", files)
	}
	if _, err := Unpack(bytes.NewReader(raw), "sha256:00", "catalog/apps"); err == nil {
		t.Fatal("a wrong digest must be rejected")
	}
	raw, digest = archive(t, map[string]string{"catalog/apps/a/app.yaml": strings.Repeat("x", maxFile+1)})
	if _, err := Unpack(bytes.NewReader(raw), digest, "catalog/apps"); err == nil {
		t.Fatal("oversized files must be rejected")
	}
}

func TestParseKeepsGoodAppsWhenOthersAreBroken(t *testing.T) {
	good := func(name string) []byte { return []byte("name: " + name) }
	apps, err := Parse(map[string][]byte{
		"zeta/app.yaml": good("Zeta"), "zeta/defaults.yaml": []byte(defaults),
		"alpha/app.yaml": good("alpha"), "alpha/defaults.yaml": []byte(defaults),
		"nodefaults/app.yaml":  good("x"),
		"typo/app.yaml":        []byte("nmae: x"),
		"kube-system/app.yaml": good("x"), "kube-system/defaults.yaml": []byte(defaults),
		"badlink/app.yaml": []byte("name: x\nlinks: [{name: a, url: 'javascript:alert(1)'}]"), "badlink/defaults.yaml": []byte(defaults),
	})
	if len(apps) != 2 || apps[0].ID != "alpha" || apps[1].ID != "zeta" || apps[0].Defaults != "a: 1\n" {
		t.Fatalf("unexpected apps: %+v", apps)
	}
	for _, id := range []string{"nodefaults", "typo", "kube-system", "badlink"} {
		if err == nil || !strings.Contains(err.Error(), "app "+id+":") {
			t.Errorf("no error reported for %s: %v", id, err)
		}
	}
}

func TestStoreKeepsLastGoodCatalog(t *testing.T) {
	raw, digest := archive(t, map[string]string{"catalog/apps/a/app.yaml": "name: A", "catalog/apps/a/defaults.yaml": defaults})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/good" {
			w.Write(raw)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	s := NewStore("catalog/apps")
	if changed, err := s.Refresh(context.Background(), srv.URL+"/good", digest, "main@1"); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if _, err := s.Refresh(context.Background(), srv.URL+"/gone", "sha256:ff", "main@2"); err == nil {
		t.Fatal("expected an error")
	}
	apps, rev, problem := s.List()
	if len(apps) != 1 || rev != "main@1" || problem == "" {
		t.Fatalf("got %v %q %q", apps, rev, problem)
	}
}
