// Package github reads workflow runs from GitHub's REST API.
package github

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/lambdalisue/carcer/internal/policy"
)

const (
	defaultBaseURL = "https://api.github.com"
	requestTimeout = 30 * time.Second
	maxBody        = 4 << 20
)

// App is a GitHub App's identity.
type App struct {
	clientID string
	key      *rsa.PrivateKey
}

// NewApp reads the App's private key.
func NewApp(clientID string, pemKey []byte) (*App, error) {
	key, err := jwt.ParseRSAPrivateKeyFromPEM(pemKey)
	if err != nil {
		return nil, fmt.Errorf("GitHub App private key: %w", err)
	}
	return &App{clientID, key}, nil
}

func (a *App) jwt(now time.Time) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: a.clientID,
		// GitHub refuses a token from the future; allow for a clock ahead of its.
		IssuedAt:  jwt.NewNumericDate(now.Add(-time.Minute)),
		ExpiresAt: jwt.NewNumericDate(now.Add(5 * time.Minute)),
	}).SignedString(a.key)
}

// Client reads runs as one installation of an App, or anonymously without one.
type Client struct {
	BaseURL        string // GitHub's public API when empty
	App            *App
	InstallationID int64

	mu      sync.Mutex
	token   string
	expires time.Time
}

// Run returns what GitHub says about a run.
func (c *Client) Run(ctx context.Context, repository string, id int64) (policy.Run, error) {
	token, err := c.installationToken(ctx)
	if err != nil {
		return policy.Run{}, err
	}
	type login struct {
		Login string `json:"login"`
	}
	type repo struct {
		FullName string `json:"full_name"`
	}
	var r struct {
		ID              int64  `json:"id"`
		Event           string `json:"event"`
		Path            string `json:"path"`
		HeadBranch      string `json:"head_branch"`
		Actor           login  `json:"actor"`
		TriggeringActor login  `json:"triggering_actor"`
		Repository      repo   `json:"repository"`
		HeadRepository  repo   `json:"head_repository"`
	}
	path := fmt.Sprintf("/repos/%s/actions/runs/%d", repository, id)
	if err := c.do(ctx, http.MethodGet, path, token, nil, &r); err != nil {
		return policy.Run{}, err
	}
	if r.ID != id {
		return policy.Run{}, fmt.Errorf("asked for run %d, got %d", id, r.ID)
	}
	return policy.Run{
		ID:              r.ID,
		Repository:      r.Repository.FullName,
		HeadRepository:  r.HeadRepository.FullName,
		Event:           r.Event,
		WorkflowPath:    r.Path,
		Ref:             r.HeadBranch,
		Actor:           r.Actor.Login,
		TriggeringActor: r.TriggeringActor.Login,
	}, nil
}

func (c *Client) installationToken(ctx context.Context) (string, error) {
	if c.App == nil {
		return "", nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if now.Add(time.Minute).Before(c.expires) {
		return c.token, nil
	}
	signed, err := c.App.jwt(now)
	if err != nil {
		return "", err
	}
	var t struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	body := []byte(`{"permissions":{"actions":"read"}}`)
	path := fmt.Sprintf("/app/installations/%d/access_tokens", c.InstallationID)
	if err := c.do(ctx, http.MethodPost, path, signed, body, &t); err != nil {
		return "", err
	}
	c.token, c.expires = t.Token, t.ExpiresAt
	return c.token, nil
}

func (c *Client) do(ctx context.Context, method, path, token string, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	base := c.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "carcer")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return nil
}
