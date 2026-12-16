package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

func TestOIDCClientRetriesFailedDiscovery(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"issuer":"` + srv.URL + `","authorization_endpoint":"` + srv.URL + `/auth","token_endpoint":"` + srv.URL + `/token","jwks_uri":"` + srv.URL + `/certs"}`))
	}))
	defer srv.Close()

	c := newOIDCClient(srv.URL, "client", "secret", "https://example.test/oauth/callback")
	now := time.Unix(0, 0)
	c.now = func() time.Time { return now }
	calls := 0
	up := false
	c.discover = func(ctx context.Context, issuer string) (*oidc.Provider, error) {
		calls++
		if !up {
			return nil, errors.New("connection refused")
		}
		return oidc.NewProvider(ctx, issuer)
	}

	if _, _, err := c.get(context.Background()); !errors.Is(err, errOIDCUnavailable) {
		t.Fatalf("first get: err = %v, want errOIDCUnavailable", err)
	}

	up = true
	now = now.Add(oidcRetryInterval / 2)
	if _, _, err := c.get(context.Background()); !errors.Is(err, errOIDCUnavailable) {
		t.Fatalf("get within retry interval: err = %v, want errOIDCUnavailable", err)
	}
	if calls != 1 {
		t.Fatalf("discovery calls within retry interval = %d, want 1", calls)
	}

	now = now.Add(oidcRetryInterval)
	cfg, verifier, err := c.get(context.Background())
	if err != nil || cfg == nil || verifier == nil {
		t.Fatalf("get after retry interval: cfg=%v verifier=%v err=%v", cfg, verifier, err)
	}
	if cfg.Endpoint.AuthURL != srv.URL+"/auth" || cfg.RedirectURL != "https://example.test/oauth/callback" {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	if _, _, err := c.get(context.Background()); err != nil || calls != 2 {
		t.Fatalf("cached get: err=%v calls=%d, want nil and 2", err, calls)
	}
}

func TestNewOIDCClientNilWhenUnconfigured(t *testing.T) {
	if c := newOIDCClient("https://issuer.test", "client", "", "x"); c != nil {
		t.Fatal("want nil client without a client secret")
	}
}
