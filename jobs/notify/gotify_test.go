package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGotifySendsClickURL(t *testing.T) {
	var got map[string]any
	var key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/message" {
			t.Errorf("path = %s", r.URL.Path)
		}
		key = r.Header.Get("X-Gotify-Key")
		json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()

	g := &Gotify{URL: srv.URL + "/", Token: "test-token"}
	if err := g.Send(context.Background(), Msg{Title: "T", Message: "M", Priority: 5, ClickURL: "https://x/fix"}); err != nil {
		t.Fatal(err)
	}
	if key != "test-token" || got["title"] != "T" || got["priority"].(float64) != 5 {
		t.Fatalf("unexpected request: key=%q body=%v", key, got)
	}
	click := got["extras"].(map[string]any)["client::notification"].(map[string]any)["click"].(map[string]any)["url"]
	if click != "https://x/fix" {
		t.Fatalf("click url = %v", click)
	}
}

func TestGotifyWithoutTokenIsNoop(t *testing.T) {
	g := &Gotify{URL: "http://127.0.0.1:1"}
	if err := g.Send(context.Background(), Msg{Title: "T"}); err != nil {
		t.Fatalf("expected no-op, got %v", err)
	}
}
