package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/lambdalisue/carcer/internal/policy"
)

const runJSON = `{
  "id": 42, "event": "release", "path": ".github/workflows/release.yml",
  "head_branch": "v1.0.0",
  "actor": {"login": "me"}, "triggering_actor": {"login": "you"},
  "repository": {"full_name": "o/r"}, "head_repository": {"full_name": "fork/r"}
}`

func TestRunReadsWhatThePolicyJudges(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/actions/runs/42" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("sent credentials without having any: %s", got)
		}
		_, _ = io.WriteString(w, runJSON)
	}))
	defer srv.Close()

	got, err := (&Client{BaseURL: srv.URL}).Run(context.Background(), "o/r", 42)
	if err != nil {
		t.Fatal(err)
	}
	want := policy.Run{
		ID: 42, Repository: "o/r", HeadRepository: "fork/r", Event: "release",
		WorkflowPath: ".github/workflows/release.yml", Ref: "v1.0.0",
		Actor: "me", TriggeringActor: "you",
	}
	if got != want {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestDeletedForkHasNoHeadRepository(t *testing.T) {
	srv := serve(http.StatusOK, `{"id": 42, "repository": {"full_name": "o/r"}, "head_repository": null}`)
	defer srv.Close()
	got, err := (&Client{BaseURL: srv.URL}).Run(context.Background(), "o/r", 42)
	if err != nil {
		t.Fatal(err)
	}
	if got.HeadRepository != "" {
		t.Errorf("head repository = %q, want none", got.HeadRepository)
	}
}

func TestRunFailsRatherThanGuess(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"an error status":       {http.StatusNotFound, runJSON},
		"a body that is cut":    {http.StatusOK, runJSON[:40]},
		"an answer for another": {http.StatusOK, strings.Replace(runJSON, "42", "43", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			srv := serve(c.status, c.body)
			defer srv.Close()
			if _, err := (&Client{BaseURL: srv.URL}).Run(context.Background(), "o/r", 42); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestAppTokenIsNarrowedAndReused(t *testing.T) {
	key, pemKey := newKey(t)
	issued := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.URL.Path == "/app/installations/7/access_tokens" {
			issued++
			claims := jwt.RegisteredClaims{}
			if _, err := jwt.ParseWithClaims(bearer, &claims, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }); err != nil {
				t.Errorf("app token: %v", err)
			}
			if claims.Issuer != "client" {
				t.Errorf("issuer = %q", claims.Issuer)
			}
			var body struct {
				Permissions map[string]string `json:"permissions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if len(body.Permissions) != 1 || body.Permissions["actions"] != "read" {
				t.Errorf("asked for %v, want only actions: read", body.Permissions)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "installation", "expires_at": time.Now().Add(time.Hour)})
			return
		}
		if bearer != "installation" {
			t.Errorf("run asked with %q", bearer)
		}
		_, _ = io.WriteString(w, runJSON)
	}))
	defer srv.Close()

	app, err := NewApp("client", pemKey)
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{BaseURL: srv.URL, App: app, InstallationID: 7}
	for range 2 {
		if _, err := c.Run(context.Background(), "o/r", 42); err != nil {
			t.Fatal(err)
		}
	}
	if issued != 1 {
		t.Errorf("issued %d tokens for two lookups", issued)
	}
}

func serve(status int, body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
}

func newKey(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
}
