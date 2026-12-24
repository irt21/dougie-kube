// Package apps installs and configures catalog apps by writing Flux objects.
// All state lives in the cluster.
package apps

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	kustomizev1 "github.com/fluxcd/kustomize-controller/api/v1"
	"github.com/fluxcd/pkg/apis/kustomize"
	fluxmeta "github.com/fluxcd/pkg/apis/meta"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/irt21/dougie-kube/internal/catalog"
)

const (
	AppLabel        = "dougie-kube.io/app"
	setupAnnotation = "dougie-kube.io/setup"
	watchLabel      = "reconcile.fluxcd.io/watch"
	valuesKey       = "values.yaml"
	maxValues       = 512 << 10

	// Holds the first install back until the user's values are in place.
	suspendPatch = `[{"op":"add","path":"/spec/suspend","value":true}]`
)

var (
	ErrNotFound = errors.New("app not found")
	ErrInvalid  = errors.New("invalid values")
	// ErrConflict means the request does not fit the current cluster state.
	ErrConflict = errors.New("conflict")
)

func conflict(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, a...))
}

type Service struct {
	// Client reads Flux objects and namespaces from a cache.
	Client client.Client
	// Live reads straight from the API server: used for values, which are never
	// cached, and before destructive steps, where stale data is not acceptable.
	Live      client.Reader
	Catalog   *catalog.Store
	Namespace string // where the app Kustomizations live
	Source    client.ObjectKey
	Root      string // catalog path inside the source
	// SetupTimeout limits the wait for Flux to create a new app's namespace.
	SetupTimeout time.Duration
}

type Release struct {
	Version      int       `json:"version"`
	Status       string    `json:"status"`
	ChartVersion string    `json:"chartVersion"`
	AppVersion   string    `json:"appVersion"`
	Deployed     time.Time `json:"deployed"`
}

type App struct {
	catalog.App
	State   State  `json:"state"`
	Message string `json:"message,omitempty"`
	// Retained is set when the app is uninstalled but its namespace remains.
	Retained  bool      `json:"retained"`
	InCatalog bool      `json:"inCatalog"`
	History   []Release `json:"history,omitempty"`
}

// Values are a user's overrides. Versions are the resourceVersions they were
// read at, empty when the object did not exist.
type Values struct {
	Overrides        string `json:"overrides"`
	OverridesVersion string `json:"overridesVersion"`
	Secrets          string `json:"secrets"`
	SecretsVersion   string `json:"secretsVersion"`
}

func (s *Service) List(ctx context.Context) ([]App, error) {
	var list kustomizev1.KustomizationList
	if err := s.Client.List(ctx, &list, client.InNamespace(s.Namespace), client.HasLabels{AppLabel}); err != nil {
		return nil, err
	}
	known, _, _ := s.Catalog.List()
	ids := make([]string, 0, len(known))
	for _, a := range known {
		ids = append(ids, a.ID)
	}
	for _, ks := range list.Items { // installed, but since removed from the catalog
		if !slices.Contains(ids, ks.Name) {
			ids = append(ids, ks.Name)
		}
	}
	out := make([]App, 0, len(ids))
	for _, id := range ids {
		app, err := s.Get(ctx, id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, app)
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, id string) (App, error) {
	entry, inCatalog := s.Catalog.Get(id)
	ks, hr, ns, err := s.objects(ctx, s.Client, id)
	if err != nil {
		return App{}, err
	}
	if !inCatalog {
		if ks == nil {
			return App{}, ErrNotFound
		}
		entry = catalog.App{ID: id, Name: id, Description: "No longer in the catalog."}
	}
	app := App{App: entry, InCatalog: inCatalog}
	app.State, app.Message = deriveState(ks, hr, ns, time.Now())
	app.Retained = app.State == NotInstalled && ownedBy(ns, id)
	if hr != nil {
		for _, h := range hr.Status.History {
			app.History = append(app.History, Release{
				Version: h.Version, Status: h.Status, ChartVersion: h.ChartVersion,
				AppVersion: h.AppVersion, Deployed: h.LastDeployed.Time,
			})
		}
	}
	return app, nil
}

// objects fetches what makes up an app; anything missing is returned as nil.
// By catalog convention the namespace and HelmRelease are named after the app.
func (s *Service) objects(ctx context.Context, r client.Reader, id string) (*kustomizev1.Kustomization, *helmv2.HelmRelease, *corev1.Namespace, error) {
	ks, err := get(ctx, r, client.ObjectKey{Namespace: s.Namespace, Name: id}, &kustomizev1.Kustomization{})
	if err != nil {
		return nil, nil, nil, err
	}
	if ks != nil && ks.Labels[AppLabel] != id {
		ks = nil // someone else's Kustomization
	}
	hr, err := get(ctx, r, client.ObjectKey{Namespace: id, Name: id}, &helmv2.HelmRelease{})
	if err != nil {
		return nil, nil, nil, err
	}
	ns, err := get(ctx, r, client.ObjectKey{Name: id}, &corev1.Namespace{})
	if err != nil {
		return nil, nil, nil, err
	}
	if hr != nil && ks == nil && !ownedBy(ns, id) {
		hr = nil // the user's own release that happens to share the name
	}
	return ks, hr, ns, nil
}

func get[T client.Object](ctx context.Context, r client.Reader, key client.ObjectKey, obj T) (T, error) {
	var none T
	if err := r.Get(ctx, key, obj); err != nil {
		return none, client.IgnoreNotFound(err)
	}
	return obj, nil
}

func ownedBy(ns *corev1.Namespace, id string) bool {
	return ns != nil && ns.Labels[AppLabel] == id
}

// Install deploys an app. With values, the app is held back until they are
// stored, so the very first start already uses them. Calling it again for an
// app whose setup was interrupted finishes the setup.
func (s *Service) Install(ctx context.Context, id string, values *Values) error {
	if _, ok := s.Catalog.Get(id); !ok {
		return ErrNotFound
	}
	if values != nil {
		if err := values.validate(); err != nil {
			return err
		}
	}
	ks, hr, ns, err := s.objects(ctx, s.Live, id)
	if err != nil {
		return err
	}
	switch {
	case ks != nil && !ks.DeletionTimestamp.IsZero(), ks == nil && hr != nil:
		return conflict("%s is still being uninstalled", id)
	case ks != nil && !isSetupPending(ks):
		return conflict("%s is already installed", id)
	case ns != nil && !ns.DeletionTimestamp.IsZero():
		return conflict("the data of %s is still being deleted", id)
	case ns != nil && !ownedBy(ns, id):
		return conflict("a namespace named %q already exists and was not created by dougie-kube", id)
	}

	if ks == nil {
		ks = s.kustomization(id)
		if values != nil && ns == nil {
			ks.Annotations = map[string]string{setupAnnotation: "pending"}
			ks.Spec.Patches = []kustomize.Patch{{
				Patch:  suspendPatch,
				Target: &kustomize.Selector{Kind: "HelmRelease"},
			}}
		} else if values != nil {
			// Reinstall: the namespace is already there, so no need to hold back.
			if err := s.writeValues(ctx, id, *values); err != nil {
				return err
			}
		}
		if err := s.Client.Create(ctx, ks); err != nil {
			if apierrors.IsAlreadyExists(err) {
				return conflict("%s is already installed", id)
			}
			return err
		}
	}
	if !isSetupPending(ks) {
		return nil
	}

	err = wait.PollUntilContextTimeout(ctx, 500*time.Millisecond, s.SetupTimeout, true, func(ctx context.Context) (bool, error) {
		ns, err := get(ctx, s.Live, client.ObjectKey{Name: id}, &corev1.Namespace{})
		return ownedBy(ns, id), err
	})
	if err != nil {
		return fmt.Errorf("Flux has not created the namespace yet; try finishing the setup again shortly: %w", err)
	}
	if values != nil {
		if err := s.writeValues(ctx, id, *values); err != nil {
			return err
		}
	}
	base := ks.DeepCopy()
	delete(ks.Annotations, setupAnnotation)
	ks.Spec.Patches = nil
	return s.Client.Patch(ctx, ks, client.MergeFrom(base))
}

func (s *Service) kustomization(id string) *kustomizev1.Kustomization {
	return &kustomizev1.Kustomization{
		ObjectMeta: metav1.ObjectMeta{
			Name: id, Namespace: s.Namespace, Labels: map[string]string{AppLabel: id},
		},
		Spec: kustomizev1.KustomizationSpec{
			Interval:      metav1.Duration{Duration: 10 * time.Minute},
			RetryInterval: &metav1.Duration{Duration: time.Minute},
			Timeout:       &metav1.Duration{Duration: 5 * time.Minute},
			Path:          "./" + s.Root + "/" + id,
			Prune:         true,
			SourceRef: kustomizev1.CrossNamespaceSourceReference{
				Kind: sourcev1.GitRepositoryKind, Name: s.Source.Name, Namespace: s.Source.Namespace,
			},
		},
	}
}

// Uninstall removes the app. Its namespace, values and volumes stay behind.
func (s *Service) Uninstall(ctx context.Context, id string) error {
	ks, hr, _, err := s.objects(ctx, s.Live, id)
	if err != nil {
		return err
	}
	if ks == nil {
		return ErrNotFound
	}
	// Flux skips the Helm uninstall for suspended releases, which would leave
	// the app running with nothing managing it.
	if !isSetupPending(ks) && (ks.Spec.Suspend || (hr != nil && hr.Spec.Suspend)) {
		return conflict("%s is paused; resume it before uninstalling", id)
	}
	return client.IgnoreNotFound(s.Client.Delete(ctx, ks))
}

// DeleteData deletes an uninstalled app's namespace and everything in it.
func (s *Service) DeleteData(ctx context.Context, id string) error {
	ks, hr, ns, err := s.objects(ctx, s.Live, id)
	if err != nil {
		return err
	}
	if ks != nil || hr != nil {
		return conflict("uninstall %s before deleting its data", id)
	}
	if !ownedBy(ns, id) {
		return ErrNotFound
	}
	return client.IgnoreNotFound(s.Client.Delete(ctx, ns, client.Preconditions{UID: &ns.UID}))
}

// Reconcile asks Flux to check the catalog and the app right away.
func (s *Service) Reconcile(ctx context.Context, id string) error {
	ks, hr, _, err := s.objects(ctx, s.Live, id)
	if err != nil {
		return err
	}
	if ks == nil {
		return ErrNotFound
	}
	src := &sourcev1.GitRepository{ObjectMeta: metav1.ObjectMeta{Name: s.Source.Name, Namespace: s.Source.Namespace}}
	targets := []client.Object{src, ks}
	if hr != nil {
		targets = append(targets, hr)
	}
	patch := client.RawPatch("application/merge-patch+json", fmt.Appendf(nil,
		`{"metadata":{"annotations":{%q:%q}}}`, fluxmeta.ReconcileRequestAnnotation, time.Now().Format(time.RFC3339Nano)))
	for _, obj := range targets {
		if err := client.IgnoreNotFound(s.Client.Patch(ctx, obj, patch)); err != nil {
			return err
		}
	}
	return nil
}

func overridesKey(id string) client.ObjectKey {
	return client.ObjectKey{Namespace: id, Name: id + "-values"}
}
func secretsKey(id string) client.ObjectKey {
	return client.ObjectKey{Namespace: id, Name: id + "-values-secret"}
}

// GetValues returns the stored overrides, including those kept after uninstall.
func (s *Service) GetValues(ctx context.Context, id string) (Values, error) {
	var v Values
	if err := s.checkValuesAccess(ctx, id, false); err != nil {
		return v, err
	}
	cm, err := get(ctx, s.Live, overridesKey(id), &corev1.ConfigMap{})
	if err != nil {
		return v, err
	}
	if cm != nil {
		v.Overrides, v.OverridesVersion = cm.Data[valuesKey], cm.ResourceVersion
	}
	sec, err := get(ctx, s.Live, secretsKey(id), &corev1.Secret{})
	if err != nil {
		return v, err
	}
	if sec != nil {
		v.Secrets, v.SecretsVersion = string(sec.Data[valuesKey]), sec.ResourceVersion
	}
	return v, nil
}

// SetValues stores overrides. Flux watches both objects and upgrades the app.
func (s *Service) SetValues(ctx context.Context, id string, v Values) error {
	if err := v.validate(); err != nil {
		return err
	}
	if err := s.checkValuesAccess(ctx, id, true); err != nil {
		return err
	}
	return s.writeValues(ctx, id, v)
}

// checkValuesAccess keeps values reads and writes inside namespaces we own.
func (s *Service) checkValuesAccess(ctx context.Context, id string, mustExist bool) error {
	ks, _, ns, err := s.objects(ctx, s.Live, id)
	if err != nil {
		return err
	}
	if _, ok := s.Catalog.Get(id); !ok && ks == nil {
		return ErrNotFound
	}
	if ns != nil && !ownedBy(ns, id) {
		return conflict("a namespace named %q already exists and was not created by dougie-kube", id)
	}
	if ns == nil && mustExist {
		return conflict("%s is not installed", id)
	}
	return nil
}

func (s *Service) writeValues(ctx context.Context, id string, v Values) error {
	cur, err := s.GetValues(ctx, id)
	if err != nil {
		return err
	}
	// Check both before writing either, so a stale save changes nothing.
	if cur.OverridesVersion != v.OverridesVersion || cur.SecretsVersion != v.SecretsVersion {
		return conflict("the values were changed elsewhere; reload before saving")
	}
	if cur.OverridesVersion == "" || cur.Overrides != v.Overrides {
		k := overridesKey(id)
		cm := &corev1.ConfigMap{ObjectMeta: valuesMeta(k, v.OverridesVersion), Data: map[string]string{valuesKey: v.Overrides}}
		if err := s.write(ctx, cm); err != nil {
			return err
		}
	}
	if cur.Secrets != v.Secrets {
		k := secretsKey(id)
		sec := &corev1.Secret{ObjectMeta: valuesMeta(k, v.SecretsVersion), Data: map[string][]byte{valuesKey: []byte(v.Secrets)}}
		if err := s.write(ctx, sec); err != nil {
			return err
		}
	}
	return nil
}

func valuesMeta(k client.ObjectKey, version string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name: k.Name, Namespace: k.Namespace, ResourceVersion: version,
		Labels: map[string]string{watchLabel: "Enabled", AppLabel: k.Namespace},
	}
}

func (s *Service) write(ctx context.Context, obj client.Object) error {
	var err error
	if obj.GetResourceVersion() == "" {
		err = s.Client.Create(ctx, obj)
	} else {
		err = s.Client.Update(ctx, obj)
	}
	if apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) || apierrors.IsNotFound(err) {
		return conflict("the values were changed elsewhere; reload before saving")
	}
	return err
}

func (v Values) validate() error {
	for name, text := range map[string]string{"Overrides": v.Overrides, "Secret values": v.Secrets} {
		if len(text) > maxValues {
			return fmt.Errorf("%w: %s are larger than 512 KiB", ErrInvalid, name)
		}
		var m map[string]any
		if err := yaml.UnmarshalStrict([]byte(text), &m); err != nil {
			return fmt.Errorf("%w: %s must be YAML settings (key: value): %v", ErrInvalid, name, err)
		}
	}
	return nil
}
