package catalog

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

type object struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name        string            `json:"name"`
		Namespace   string            `json:"namespace"`
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Resources []string       `json:"resources"`
	Spec      map[string]any `json:"spec"`
}

var bounded = regexp.MustCompile(`^>=(\d+)\.(\d+)\.\d+ <(\d+)\.(\d+)\.0$`)

// TestRepositoryCatalog holds the apps in this repository to the format that
// the webapp relies on. See catalog/README.md.
func TestRepositoryCatalog(t *testing.T) {
	root := "../../catalog/apps"
	dirs, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, d := range dirs {
		id := d.Name()
		if !d.IsDir() {
			continue
		}
		t.Run(id, func(t *testing.T) {
			read := func(name string) []byte {
				b, err := os.ReadFile(filepath.Join(root, id, name))
				if err != nil {
					t.Fatal(err)
				}
				files[id+"/"+name] = b
				return b
			}
			read("app.yaml")
			var objs []object
			for _, name := range []string{"kustomization.yaml", "namespace.yaml", "defaults.yaml", "helmrelease.yaml"} {
				for doc := range strings.SplitSeq(string(read(name)), "\n---\n") {
					var o object
					if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					objs = append(objs, o)
				}
			}
			find := func(kind, name string) object {
				i := slices.IndexFunc(objs, func(o object) bool { return o.Kind == kind && o.Metadata.Name == name })
				if i < 0 {
					t.Fatalf("no %s named %q", kind, name)
				}
				return objs[i]
			}
			if r := find("Kustomization", "").Resources; !slices.Equal(r, []string{"namespace.yaml", "defaults.yaml", "helmrelease.yaml"}) {
				t.Errorf("unexpected kustomization resources %v", r)
			}
			ns := find("Namespace", id)
			if ns.Metadata.Labels["dougie-kube.io/app"] != id {
				t.Error("the namespace needs the label dougie-kube.io/app: " + id)
			}
			if ns.Metadata.Annotations["kustomize.toolkit.fluxcd.io/prune"] != "disabled" {
				t.Error("the namespace needs the prune: disabled annotation, or uninstalling deletes user data")
			}
			if find("ConfigMap", id+"-values-default").Metadata.Labels["reconcile.fluxcd.io/watch"] != "Enabled" {
				t.Error("the default ConfigMap needs the watch label")
			}
			for _, o := range objs {
				if o.Kind != "Kustomization" && o.Kind != "Namespace" && o.Metadata.Namespace != id {
					t.Errorf("%s %s must be in namespace %s", o.Kind, o.Metadata.Name, id)
				}
			}
			hr := find("HelmRelease", id).Spec
			if _, ok := hr["values"]; ok {
				t.Error("inline spec.values would beat the user's overrides")
			}
			refs, _ := yaml.Marshal(hr["valuesFrom"])
			want, _ := yaml.Marshal([]map[string]any{
				{"kind": "ConfigMap", "name": id + "-values-default"},
				{"kind": "ConfigMap", "name": id + "-values", "optional": true},
				{"kind": "Secret", "name": id + "-values-secret", "optional": true},
			})
			if string(refs) != string(want) {
				t.Errorf("valuesFrom is\n%s\nwant\n%s", refs, want)
			}
			version, _ := hr["chart"].(map[string]any)["spec"].(map[string]any)["version"].(string)
			if !withinMajor(version) {
				t.Errorf("chart version %q must stay within one major, like \">=1.2.0 <2.0.0\" (or one minor for 0.x)", version)
			}
		})
	}
	if apps, err := Parse(files); err != nil || len(apps) == 0 {
		t.Errorf("the webapp cannot load the catalog: %v", err)
	}
}

// withinMajor accepts ">=X.a.b <(X+1).0.0" and, as 0.x minors may break,
// ">=0.Y.b <0.(Y+1).0".
func withinMajor(v string) bool {
	m := bounded.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	n := make([]int, 4)
	for i := range n {
		for _, c := range m[i+1] {
			n[i] = n[i]*10 + int(c-'0')
		}
	}
	if n[0] == 0 {
		return n[2] == 0 && n[3] == n[1]+1
	}
	return n[2] == n[0]+1 && n[3] == 0
}
