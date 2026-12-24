package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	kustomizev1 "github.com/fluxcd/kustomize-controller/api/v1"
	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/irt21/dougie-kube/internal/apps"
	"github.com/irt21/dougie-kube/internal/auth"
	"github.com/irt21/dougie-kube/internal/catalog"
)

func setup(t *testing.T) (http.Handler, client.Client, string) {
	t.Helper()
	k := fake.NewClientBuilder().Build()
	a := auth.New(k, k, "dougie-kube")
	if err := a.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	var s corev1.Secret
	if err := k.Get(t.Context(), client.ObjectKey{Namespace: "dougie-kube", Name: auth.SecretName}, &s); err != nil {
		t.Fatal(err)
	}
	srv := &Server{Auth: a, Hub: NewHub(), Catalog: catalog.NewStore("x"), Static: fstest.MapFS{"index.html": {Data: []byte("<html>")}}}
	return srv.Handler(), k, string(s.Data["initialPassword"])
}

func do(h http.Handler, method, path, body string, edit func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if edit != nil {
		edit(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func login(t *testing.T, h http.Handler, password string) *http.Cookie {
	t.Helper()
	w := do(h, "POST", "/api/login", `{"password":"`+password+`"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	return w.Result().Cookies()[0]
}

func TestEveryAPIRouteNeedsLogin(t *testing.T) {
	h, _, _ := setup(t)
	for _, route := range []string{
		"GET /api/apps", "GET /api/catalog", "GET /api/apps/x", "POST /api/apps/x", "DELETE /api/apps/x",
		"DELETE /api/apps/x/data", "POST /api/apps/x/reconcile", "GET /api/apps/x/values", "PUT /api/apps/x/values", "GET /api/events",
	} {
		method, path, _ := strings.Cut(route, " ")
		if w := do(h, method, path, "{}", nil); w.Code != http.StatusUnauthorized {
			t.Errorf("%s returned %d", route, w.Code)
		}
	}
}

func TestSessions(t *testing.T) {
	h, _, password := setup(t)
	if w := do(h, "POST", "/api/login", `{"password":"nope"}`, nil); w.Code != http.StatusUnauthorized || len(w.Result().Cookies()) != 0 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	c := login(t, h, password)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Error("the session cookie is not locked down")
	}
	get := func(value string) int {
		return do(h, "GET", "/api/catalog", "", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: c.Name, Value: value}) }).Code
	}
	if code := get(c.Value); code != http.StatusOK {
		t.Errorf("valid session returned %d", code)
	}
	if code := get("9" + c.Value); code != http.StatusUnauthorized {
		t.Errorf("session with a changed expiry returned %d", code)
	}
	if code := get("garbage"); code != http.StatusUnauthorized {
		t.Errorf("garbage session returned %d", code)
	}
}

func TestChangedPasswordEndsSessions(t *testing.T) {
	h, k, password := setup(t)
	c := login(t, h, password)
	var s corev1.Secret
	key := client.ObjectKey{Namespace: "dougie-kube", Name: auth.SecretName}
	if err := k.Get(t.Context(), key, &s); err != nil {
		t.Fatal(err)
	}
	s.Data["passwordHash"], _ = bcrypt.GenerateFromPassword([]byte("new"), bcrypt.MinCost)
	if err := k.Update(t.Context(), &s); err != nil {
		t.Fatal(err)
	}
	fresh := &Server{Auth: auth.New(k, k, "dougie-kube"), Hub: NewHub(), Catalog: catalog.NewStore("x")}
	h = fresh.Handler()
	if w := do(h, "GET", "/api/catalog", "", func(r *http.Request) { r.AddCookie(c) }); w.Code != http.StatusUnauthorized {
		t.Errorf("old session returned %d", w.Code)
	}
	login(t, h, "new")
}

func TestLoginIsRateLimited(t *testing.T) {
	h, _, _ := setup(t)
	last := 0
	for range 12 {
		last = do(h, "POST", "/api/login", `{"password":"nope"}`, nil).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("last attempt returned %d", last)
	}
}

func TestCrossOriginWritesAreRejected(t *testing.T) {
	h, _, password := setup(t)
	c := login(t, h, password)
	w := do(h, "POST", "/api/apps/x", "{}", func(r *http.Request) {
		r.AddCookie(c)
		r.Header.Set("Origin", "https://evil.example")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if w.Code != http.StatusForbidden {
		t.Errorf("returned %d", w.Code)
	}
}

func TestWritesOutliveTheBrowser(t *testing.T) {
	scheme := runtime.NewScheme()
	clientgoscheme.AddToScheme(scheme)
	kustomizev1.AddToScheme(scheme)
	helmv2.AddToScheme(scheme)
	var ctxErr error
	k := interceptor.NewClient(fake.NewClientBuilder().WithScheme(scheme).Build(), interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if _, ok := obj.(*kustomizev1.Kustomization); ok {
				ctxErr = ctx.Err()
			}
			return c.Get(ctx, key, obj, opts...)
		},
	})
	a := auth.New(k, k, "dougie-kube")
	if err := a.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	var s corev1.Secret
	if err := k.Get(t.Context(), client.ObjectKey{Namespace: "dougie-kube", Name: auth.SecretName}, &s); err != nil {
		t.Fatal(err)
	}
	store := catalog.NewStore("x")
	h := (&Server{Auth: a, Hub: NewHub(), Catalog: store, Apps: &apps.Service{Client: k, Live: k, Catalog: store, Namespace: "dougie-kube"}}).Handler()
	c := login(t, h, string(s.Data["initialPassword"]))
	w := do(h, "DELETE", "/api/apps/x", "", func(r *http.Request) {
		r.AddCookie(c)
		ctx, cancel := context.WithCancel(r.Context())
		cancel()
		*r = *r.WithContext(ctx)
	})
	if w.Code != http.StatusNotFound || ctxErr != nil {
		t.Errorf("returned %d, context error %v", w.Code, ctxErr)
	}
}

func TestStaticFallsBackToIndex(t *testing.T) {
	h, _, _ := setup(t)
	if w := do(h, "GET", "/apps/podinfo", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<html>") {
		t.Errorf("client route returned %d", w.Code)
	}
	if w := do(h, "GET", "/assets/missing.js", "", nil); w.Code != http.StatusNotFound {
		t.Errorf("missing asset returned %d", w.Code)
	}
}
