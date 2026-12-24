// Command checkcatalog renders every catalog app with its default values, the
// way Flux would, and checks that uninstalling cannot delete a user's volumes.
// It needs kubectl and helm. Format rules are covered by internal/catalog.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"sigs.k8s.io/yaml"
)

type object struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name        string            `json:"name"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Data map[string]string `json:"data"`
	Spec struct {
		AccessModes          []string `json:"accessModes"`
		VolumeClaimTemplates []object `json:"volumeClaimTemplates"`

		URL   string `json:"url"`
		Chart struct {
			Spec struct {
				Chart   string `json:"chart"`
				Version string `json:"version"`
			} `json:"spec"`
		} `json:"chart"`
	} `json:"spec"`
}

func main() {
	dirs, err := filepath.Glob("catalog/apps/*")
	if err != nil || len(dirs) == 0 {
		fmt.Fprintln(os.Stderr, "no apps found; run this from the repository root")
		os.Exit(1)
	}
	results := make([]error, len(dirs))
	var wg sync.WaitGroup
	for i, dir := range dirs {
		wg.Go(func() { results[i] = check(dir) })
	}
	wg.Wait()
	failed := false
	for i, err := range results {
		if err != nil {
			failed = true
			fmt.Printf("FAIL %s: %v\n", filepath.Base(dirs[i]), err)
		} else {
			fmt.Printf("ok   %s\n", filepath.Base(dirs[i]))
		}
	}
	if failed {
		os.Exit(1)
	}
}

func check(dir string) error {
	id := filepath.Base(dir)
	built, err := output("", "kubectl", "kustomize", dir)
	if err != nil {
		return err
	}
	objs, err := parse(built)
	if err != nil {
		return err
	}
	var url, chart, version, values string
	for _, o := range objs {
		switch o.Kind {
		case "HelmRepository":
			url = o.Spec.URL
		case "HelmRelease":
			chart, version = o.Spec.Chart.Spec.Chart, o.Spec.Chart.Spec.Version
		case "ConfigMap":
			values = o.Data["values.yaml"]
		}
	}
	args := []string{"template", id, "--namespace", id, "--version", version, "--values", "-"}
	if strings.HasPrefix(url, "oci://") {
		args = append(args, url+"/"+chart)
	} else {
		args = append(args, chart, "--repo", url)
	}
	rendered, err := output(values, "helm", args...)
	if err != nil {
		return err
	}
	if objs, err = parse(rendered); err != nil {
		return err
	}
	if len(objs) == 0 {
		return errors.New("the chart renders nothing")
	}
	for _, o := range objs {
		claims := o.Spec.VolumeClaimTemplates
		if o.Kind == "PersistentVolumeClaim" {
			claims = []object{o}
		}
		for _, c := range claims {
			if len(c.Spec.AccessModes) == 0 || slices.Contains(c.Spec.AccessModes, "") {
				return fmt.Errorf("volume %s has no access mode, which Kubernetes rejects", c.Metadata.Name)
			}
		}
		if o.Kind == "PersistentVolumeClaim" && o.Metadata.Annotations["helm.sh/resource-policy"] != "keep" {
			return fmt.Errorf("volume %s would be deleted on uninstall; it needs the annotation helm.sh/resource-policy: keep", o.Metadata.Name)
		}
	}
	return nil
}

func output(stdin, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %v\n%s", name, args[0], err, stderr.String())
	}
	return string(out), nil
}

func parse(stream string) ([]object, error) {
	var objs []object
	for doc := range strings.SplitSeq("\n"+stream, "\n---") {
		var o object
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			return nil, err
		}
		if o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs, nil
}
