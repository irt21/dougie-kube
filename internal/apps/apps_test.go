package apps

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	kustomizev1 "github.com/fluxcd/kustomize-controller/api/v1"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/irt21/dougie-kube/internal/catalog"
)

// k8s talks to a real API server, without any controllers: tests play the part
// of Flux themselves. `make test` provides the binaries and the Flux CRDs.
var k8s client.Client

func TestMain(m *testing.M) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		fmt.Fprintln(os.Stderr, "KUBEBUILDER_ASSETS is not set; run the tests with `make test`")
		os.Exit(1)
	}
	scheme := runtime.NewScheme()
	clientgoscheme.AddToScheme(scheme)
	helmv2.AddToScheme(scheme)
	kustomizev1.AddToScheme(scheme)
	sourcev1.AddToScheme(scheme)
	env := &envtest.Environment{CRDDirectoryPaths: []string{"../../.dev/crds"}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	if err != nil {
		panic(err)
	}
	k8s, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		panic(err)
	}
	if err := k8s.Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "dougie-kube"}}); err != nil {
		panic(err)
	}
	code := m.Run()
	env.Stop()
	os.Exit(code)
}

// service returns a Service whose catalog has a single app with the given id.
// Every test uses its own id, and with it its own namespace.
func service(t *testing.T, id string) *Service {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{"app.yaml": "name: " + id, "defaults.yaml": "data: {values.yaml: 'a: 1'}"} {
		tw.WriteHeader(&tar.Header{Name: "catalog/apps/" + id + "/" + name, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(buf.Bytes()) }))
	defer srv.Close()
	store := catalog.NewStore("catalog/apps")
	if _, err := store.Refresh(t.Context(), srv.URL, fmt.Sprintf("sha256:%x", sha256.Sum256(buf.Bytes())), "test"); err != nil {
		t.Fatal(err)
	}
	return &Service{
		Client: k8s, Live: k8s, Catalog: store, Namespace: "dougie-kube", Root: "catalog/apps",
		Source: client.ObjectKey{Namespace: "flux-system", Name: "dougie-kube"}, SetupTimeout: 2 * time.Second,
	}
}

func createNamespace(t *testing.T, name string, labels map[string]string) {
	t.Helper()
	if err := k8s.Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}); err != nil {
		t.Fatal(err)
	}
}

func kustomizationOf(t *testing.T, id string) *kustomizev1.Kustomization {
	t.Helper()
	ks, err := get(t.Context(), k8s, client.ObjectKey{Namespace: "dougie-kube", Name: id}, &kustomizev1.Kustomization{})
	if err != nil {
		t.Fatal(err)
	}
	return ks
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

func TestInstallWithDefaults(t *testing.T) {
	s := service(t, "plain")
	must(t, s.Install(t.Context(), "plain", nil))
	ks := kustomizationOf(t, "plain")
	if len(ks.Spec.Patches) != 0 || ks.Spec.Path != "./catalog/apps/plain" || !ks.Spec.Prune {
		t.Fatalf("unexpected spec: %+v", ks.Spec)
	}
	wantErr(t, s.Install(t.Context(), "plain", nil), ErrConflict)
	wantErr(t, s.Install(t.Context(), "unknown", nil), ErrNotFound)
}

func TestCustomInstallIsHeldBackUntilValuesAreStored(t *testing.T) {
	s := service(t, "custom")
	s.SetupTimeout = 10 * time.Second
	held := make(chan bool, 1)
	go func() { // Flux: create the namespace once the Kustomization appears
		for {
			ks, _ := get(context.Background(), k8s, client.ObjectKey{Namespace: "dougie-kube", Name: "custom"}, &kustomizev1.Kustomization{})
			if ks != nil {
				held <- len(ks.Spec.Patches) == 1 && ks.Spec.Patches[0].Patch == suspendPatch && isSetupPending(ks)
				k8s.Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "custom", Labels: map[string]string{AppLabel: "custom"}}})
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	must(t, s.Install(t.Context(), "custom", &Values{Overrides: "a: 2 # mine\n", Secrets: "pw: x"}))
	if !<-held {
		t.Fatal("the release was not held back")
	}
	if ks := kustomizationOf(t, "custom"); len(ks.Spec.Patches) != 0 || isSetupPending(ks) {
		t.Fatal("the release was not let go")
	}
	v, err := s.GetValues(t.Context(), "custom")
	must(t, err)
	if v.Overrides != "a: 2 # mine\n" || v.Secrets != "pw: x" {
		t.Fatalf("values not stored as typed: %+v", v)
	}
	var cm corev1.ConfigMap
	must(t, k8s.Get(t.Context(), overridesKey("custom"), &cm))
	if cm.Labels[watchLabel] != "Enabled" {
		t.Fatal("Flux will not notice changes without the watch label")
	}
}

func TestInterruptedSetupCanBeFinished(t *testing.T) {
	s := service(t, "interrupted")
	s.SetupTimeout = 300 * time.Millisecond
	if err := s.Install(t.Context(), "interrupted", &Values{Overrides: "a: 2"}); err == nil {
		t.Fatal("expected a timeout: nothing creates the namespace")
	}
	app, err := s.Get(t.Context(), "interrupted")
	must(t, err)
	if app.State != SetupPending {
		t.Fatalf("state is %s", app.State)
	}
	createNamespace(t, "interrupted", map[string]string{AppLabel: "interrupted"})
	must(t, s.Install(t.Context(), "interrupted", &Values{Overrides: "a: 3"}))
	if ks := kustomizationOf(t, "interrupted"); isSetupPending(ks) || len(ks.Spec.Patches) != 0 {
		t.Fatal("setup was not finished")
	}
}

func TestForeignNamespaceIsNeverTouched(t *testing.T) {
	s := service(t, "foreign")
	createNamespace(t, "foreign", nil)
	wantErr(t, s.Install(t.Context(), "foreign", nil), ErrConflict)
	wantErr(t, s.Install(t.Context(), "foreign", &Values{}), ErrConflict)
	wantErr(t, s.SetValues(t.Context(), "foreign", Values{}), ErrConflict)
	_, err := s.GetValues(t.Context(), "foreign")
	wantErr(t, err, ErrConflict)
	wantErr(t, s.DeleteData(t.Context(), "foreign"), ErrNotFound)
	if kustomizationOf(t, "foreign") != nil {
		t.Fatal("a Kustomization was created")
	}
}

func TestStaleAndInvalidSaves(t *testing.T) {
	s := service(t, "saves")
	createNamespace(t, "saves", map[string]string{AppLabel: "saves"})
	must(t, s.SetValues(t.Context(), "saves", Values{Overrides: "a: 1"}))
	first, err := s.GetValues(t.Context(), "saves")
	must(t, err)
	if first.SecretsVersion != "" {
		t.Fatal("an empty Secret was created")
	}
	edit := first
	edit.Overrides, edit.Secrets = "a: 2", "pw: x"
	must(t, s.SetValues(t.Context(), "saves", edit))

	stale := first
	stale.Overrides, stale.Secrets = "a: 3", "pw: y"
	wantErr(t, s.SetValues(t.Context(), "saves", stale), ErrConflict)
	for _, bad := range []string{"a: [", "- a\n- b", "just text", "a: 1\na: 2"} {
		wantErr(t, s.SetValues(t.Context(), "saves", Values{Overrides: bad}), ErrInvalid)
	}
	now, err := s.GetValues(t.Context(), "saves")
	must(t, err)
	if now.Overrides != "a: 2" || now.Secrets != "pw: x" {
		t.Fatalf("a rejected save changed the values: %+v", now)
	}
}

func TestUninstallKeepsDataAndRefusesPausedApps(t *testing.T) {
	s := service(t, "leave")
	createNamespace(t, "leave", map[string]string{AppLabel: "leave"})
	must(t, s.Install(t.Context(), "leave", &Values{Overrides: "a: 2"}))
	wantErr(t, s.DeleteData(t.Context(), "leave"), ErrConflict)

	ks := kustomizationOf(t, "leave")
	ks.Spec.Suspend = true
	must(t, k8s.Update(t.Context(), ks))
	wantErr(t, s.Uninstall(t.Context(), "leave"), ErrConflict)
	ks.Spec.Suspend = false
	must(t, k8s.Update(t.Context(), ks))
	must(t, s.Uninstall(t.Context(), "leave"))

	app, err := s.Get(t.Context(), "leave")
	must(t, err)
	if app.State != NotInstalled || !app.Retained {
		t.Fatalf("state %s, retained %v", app.State, app.Retained)
	}
	if v, err := s.GetValues(t.Context(), "leave"); err != nil || v.Overrides != "a: 2" {
		t.Fatalf("values were not kept: %+v %v", v, err)
	}
	must(t, s.DeleteData(t.Context(), "leave"))
	if app, err = s.Get(t.Context(), "leave"); err != nil || app.State != DeletingData {
		t.Fatalf("state %s, error %v", app.State, err)
	}
}
