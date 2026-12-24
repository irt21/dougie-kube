// Command dougie serves the dougie-kube webapp.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	kustomizev1 "github.com/fluxcd/kustomize-controller/api/v1"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	toolscache "k8s.io/client-go/tools/cache"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/irt21/dougie-kube/internal/api"
	"github.com/irt21/dougie-kube/internal/apps"
	"github.com/irt21/dougie-kube/internal/auth"
	"github.com/irt21/dougie-kube/internal/catalog"
	"github.com/irt21/dougie-kube/web"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("exiting", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	ctrl.SetLogger(logr.FromSlogHandler(slog.Default().Handler()))
	namespace := env("NAMESPACE", "dougie-kube")
	source := client.ObjectKey{Namespace: env("SOURCE_NAMESPACE", "flux-system"), Name: env("SOURCE_NAME", "dougie-kube")}
	root := env("CATALOG_PATH", "catalog/apps")

	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		clientgoscheme.AddToScheme, helmv2.AddToScheme, kustomizev1.AddToScheme, sourcev1.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			return err
		}
	}
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	kcache, err := cache.New(cfg, cache.Options{
		Scheme: scheme,
		ByObject: map[client.Object]cache.ByObject{
			&kustomizev1.Kustomization{}: {Namespaces: map[string]cache.Config{namespace: {}}},
			&sourcev1.GitRepository{}:    {Namespaces: map[string]cache.Config{source.Namespace: {}}},
		},
	})
	if err != nil {
		return err
	}
	live, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	cached, err := client.New(cfg, client.Options{Scheme: scheme, Cache: &client.CacheOptions{Reader: kcache}})
	if err != nil {
		return err
	}

	store := catalog.NewStore(root)
	hub := api.NewHub()
	sourceChanged := make(chan struct{}, 1)
	for _, obj := range []client.Object{
		&kustomizev1.Kustomization{}, &helmv2.HelmRelease{}, &corev1.Namespace{}, &sourcev1.GitRepository{},
	} {
		informer, err := kcache.GetInformer(ctx, obj, cache.BlockUntilSynced(false))
		if err != nil {
			return err
		}
		_, isSource := obj.(*sourcev1.GitRepository)
		changed := func() {
			hub.Notify()
			if isSource {
				select {
				case sourceChanged <- struct{}{}:
				default:
				}
			}
		}
		if _, err := informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
			AddFunc:    func(any) { changed() },
			UpdateFunc: func(_, _ any) { changed() },
			DeleteFunc: func(any) { changed() },
		}); err != nil {
			return err
		}
	}
	go func() {
		if err := kcache.Start(ctx); err != nil {
			slog.Error("cache stopped", "error", err)
			os.Exit(1)
		}
	}()
	syncCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if !kcache.WaitForCacheSync(syncCtx) {
		return errors.New("could not read Flux objects; is Flux 2.7 or later installed?")
	}

	admin := auth.New(live, live, namespace)
	if err := admin.Init(ctx); err != nil {
		return err
	}
	go followCatalog(ctx, kcache, source, store, sourceChanged, hub.Notify)

	static, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	server := &api.Server{
		Apps: &apps.Service{
			Client: cached, Live: live, Catalog: store, Namespace: namespace,
			Source: source, Root: root, SetupTimeout: time.Minute,
		},
		Catalog: store, Auth: admin, Hub: hub, Static: static,
	}
	srv := &http.Server{Addr: env("LISTEN", ":8080"), Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	slog.Info("listening", "address", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// followCatalog reloads the catalog whenever Flux fetches a new revision, and
// retries periodically after failures.
func followCatalog(ctx context.Context, r client.Reader, key client.ObjectKey, store *catalog.Store, changed <-chan struct{}, notify func()) {
	const minRetry, maxRetry = time.Second, 30 * time.Second
	retry := minRetry
	for {
		var repo sourcev1.GitRepository
		visible := false
		if err := r.Get(ctx, key, &repo); err != nil {
			visible = store.SetProblem("Could not find the catalog source " + key.String())
		} else if a := repo.Status.Artifact; a == nil {
			visible = store.SetProblem("Flux has not fetched the catalog yet")
		} else {
			visible, err = store.Refresh(ctx, artifactURL(a.URL), a.Digest, a.Revision)
			if err != nil {
				slog.Warn("catalog problem", "revision", a.Revision, "error", err)
				retry = min(retry*2, maxRetry)
			} else {
				retry = maxRetry
			}
		}
		if visible {
			notify()
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
			retry = minRetry
		case <-time.After(retry):
		}
	}
}

// artifactURL lets a webapp running outside the cluster go through a
// port-forward (see hack/dev-run.sh).
func artifactURL(raw string) string {
	host := os.Getenv("ARTIFACT_HOST")
	u, err := url.Parse(raw)
	if host == "" || err != nil {
		return raw
	}
	u.Host = host
	return u.String()
}
