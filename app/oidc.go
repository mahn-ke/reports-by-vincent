package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// oidcRetryInterval spaces out discovery attempts while the provider is unreachable,
// so a burst of login requests does not hammer it.
const oidcRetryInterval = 10 * time.Second

var errOIDCUnavailable = errors.New("OIDC provider unavailable")

// oidcClient discovers the OIDC provider on first use and retries until it succeeds.
// Discovering only once at startup left login disabled for good whenever the app
// started before the provider (or the proxy in front of it) was reachable.
type oidcClient struct {
	issuer, clientID, clientSecret, redirectURL string

	// discover is oidc.NewProvider; tests replace it.
	discover func(ctx context.Context, issuer string) (*oidc.Provider, error)
	now      func() time.Time

	mu          sync.Mutex
	config      *oauth2.Config
	verifier    *oidc.IDTokenVerifier
	lastAttempt time.Time
}

// newOIDCClient returns nil when OIDC is not configured.
func newOIDCClient(issuer, clientID, clientSecret, redirectURL string) *oidcClient {
	if issuer == "" || clientID == "" || clientSecret == "" {
		return nil
	}
	return &oidcClient{
		issuer:       issuer,
		clientID:     clientID,
		clientSecret: clientSecret,
		redirectURL:  redirectURL,
		discover:     oidc.NewProvider,
		now:          time.Now,
	}
}

// get returns the OAuth2 config and ID token verifier, discovering the provider if
// that has not succeeded yet. Within oidcRetryInterval of a failed attempt it returns
// errOIDCUnavailable without trying again.
func (c *oidcClient) get(ctx context.Context) (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.config != nil {
		return c.config, c.verifier, nil
	}
	if !c.lastAttempt.IsZero() && c.now().Sub(c.lastAttempt) < oidcRetryInterval {
		return nil, nil, errOIDCUnavailable
	}
	c.lastAttempt = c.now()

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	provider, err := c.discover(ctx, c.issuer)
	if err != nil {
		slog.Warn("OIDC provider discovery failed — will retry on next login", "issuer", c.issuer, "err", err)
		return nil, nil, errOIDCUnavailable
	}
	c.config = &oauth2.Config{
		ClientID:     c.clientID,
		ClientSecret: c.clientSecret,
		RedirectURL:  c.redirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}
	c.verifier = provider.Verifier(&oidc.Config{ClientID: c.clientID})
	slog.Info("OIDC enabled", "issuer", c.issuer)
	return c.config, c.verifier, nil
}
