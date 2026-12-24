// Package auth implements the single admin login.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	SecretName = "dougie-kube-admin"
	cookieName = "dougie_session"
	sessionTTL = 7 * 24 * time.Hour
	cacheTTL   = 10 * time.Second
)

var (
	ErrBadPassword = errors.New("wrong password")
	ErrTooMany     = errors.New("too many attempts, wait a few seconds")
)

type Auth struct {
	reader  client.Reader
	writer  client.Writer
	key     client.ObjectKey
	limiter *rate.Limiter

	mu     sync.Mutex
	secret *corev1.Secret
	loaded time.Time
}

func New(r client.Reader, w client.Writer, namespace string) *Auth {
	return &Auth{
		reader: r, writer: w,
		key:     client.ObjectKey{Namespace: namespace, Name: SecretName},
		limiter: rate.NewLimiter(rate.Every(3*time.Second), 10),
	}
}

// Init creates the admin Secret with a random password on first start.
func (a *Auth) Init(ctx context.Context) error {
	err := a.reader.Get(ctx, a.key, &corev1.Secret{})
	if !apierrors.IsNotFound(err) {
		return err
	}
	password := rand.Text()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	err = a.writer.Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: a.key.Name, Namespace: a.key.Namespace},
		Data: map[string][]byte{
			"initialPassword": []byte(password),
			"passwordHash":    hash,
			"sessionKey":      []byte(rand.Text() + rand.Text()),
		},
	})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

// load returns the admin Secret, cached briefly so that a changed password
// takes effect within seconds.
func (a *Auth) load(ctx context.Context) (*corev1.Secret, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.secret != nil && time.Since(a.loaded) < cacheTTL {
		return a.secret, nil
	}
	var s corev1.Secret
	if err := a.reader.Get(ctx, a.key, &s); err != nil {
		return nil, err
	}
	if len(s.Data["passwordHash"]) == 0 || len(s.Data["sessionKey"]) < 32 {
		return nil, errors.New("Secret " + a.key.String() + " needs passwordHash and a sessionKey of at least 32 bytes")
	}
	a.secret, a.loaded = &s, time.Now()
	return a.secret, nil
}

// sign covers the password hash too, so changing the password ends all sessions.
func sign(s *corev1.Secret, payload string) string {
	m := hmac.New(sha256.New, s.Data["sessionKey"])
	m.Write(s.Data["passwordHash"])
	m.Write([]byte{0})
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (a *Auth) Login(w http.ResponseWriter, r *http.Request, password string) error {
	if !a.limiter.Allow() {
		return ErrTooMany
	}
	s, err := a.load(r.Context())
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword(s.Data["passwordHash"], []byte(password)) != nil {
		return ErrBadPassword
	}
	payload := strconv.FormatInt(time.Now().Add(sessionTTL).Unix(), 10) + "." + rand.Text()
	setCookie(w, r, payload+"."+sign(s, payload), int(sessionTTL.Seconds()))
	return nil
}

func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) { setCookie(w, r, "", -1) }

func setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

// Valid reports whether the request carries a current session.
func (a *Auth) Valid(r *http.Request) (bool, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false, nil
	}
	i := strings.LastIndexByte(c.Value, '.')
	if i < 0 {
		return false, nil
	}
	payload, mac := c.Value[:i], c.Value[i+1:]
	s, err := a.load(r.Context())
	if err != nil {
		return false, err
	}
	if !hmac.Equal([]byte(mac), []byte(sign(s, payload))) {
		return false, nil
	}
	exp, _, _ := strings.Cut(payload, ".")
	unix, err := strconv.ParseInt(exp, 10, 64)
	return err == nil && time.Now().Unix() < unix, nil
}
