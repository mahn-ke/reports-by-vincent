package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// --- Return to the requested page after SSO login (notification links) ---

// rememberNext stores the page a logged-out user asked for, so the OAuth callback can return there.
func (a *App) rememberNext(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		return
	}
	sess, _ := a.store.Get(r, "oauth-state")
	sess.Values["next"] = r.URL.RequestURI()
	sess.Save(r, w)
}

// safeNext only allows local paths (no scheme, no "//host").
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	return next
}

// --- CSRF: a per-session token, checked on the new POST endpoints ---

func (a *App) csrfToken(w http.ResponseWriter, r *http.Request) string {
	sess, _ := a.store.Get(r, "session")
	if tok, ok := sess.Values["csrf"].(string); ok && tok != "" {
		return tok
	}
	tok := randomState() + randomState()
	sess.Values["csrf"] = tok
	sess.Save(r, w)
	return tok
}

func (a *App) requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			sess, _ := a.store.Get(r, "session")
			want, _ := sess.Values["csrf"].(string)
			got := r.Header.Get("X-CSRF-Token")
			if got == "" {
				got = r.FormValue("csrf")
			}
			if want == "" || subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
				http.Error(w, "invalid or missing CSRF token — reload the page and try again", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// --- Internal API / jobs clients ---

var internalClient = &http.Client{Timeout: 30 * time.Second}

// apiPost sends JSON to the internal API and decodes the JSON answer into out (if non-nil).
func (a *App) apiPost(ctx context.Context, path string, payload, out any) error {
	return postJSONTo(ctx, a.apiURL+path, payload, out)
}

func postJSONTo(ctx context.Context, url string, payload, out any) error {
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := internalClient.Do(req)
	if err != nil {
		return fmt.Errorf("POST %s: %w", url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("POST %s returned %d: %s", url, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// apiGetStatus is apiGet that also reports the HTTP status (for 404 handling).
func (a *App) apiGetStatus(ctx context.Context, path string, out any) (int, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", a.apiURL+path, nil)
	resp, err := internalClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, fmt.Errorf("GET %s returned %d", path, resp.StatusCode)
	}
	return resp.StatusCode, json.NewDecoder(resp.Body).Decode(out)
}

// proxyJSON forwards the request body to url and copies status and body back.
func proxyJSON(w http.ResponseWriter, r *http.Request, url string, limit int64) {
	req, _ := http.NewRequestWithContext(r.Context(), "POST", url, io.LimitReader(r.Body, limit))
	req.Header.Set("Content-Type", "application/json")
	resp, err := internalClient.Do(req)
	if err != nil {
		http.Error(w, `{"error":"jobs service unreachable"}`, http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, io.LimitReader(resp.Body, 1<<20))
}
