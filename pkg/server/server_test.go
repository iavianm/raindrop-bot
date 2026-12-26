package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iavianm/raindrop_go_bot/pkg/raindrop"
	"github.com/iavianm/raindrop_go_bot/pkg/storage"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newServer(t *testing.T, status int, body string) (*Server, *storage.Storage) {
	t.Helper()

	original := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = original })

	db, err := storage.New(filepath.Join(t.TempDir(), "bot.db"))
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.SaveState("good", 42); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	return NewServer(raindrop.New("id", "secret", "uri"), db), db
}

func callback(s *Server, query string) int {
	w := httptest.NewRecorder()
	s.handleCallback(w, httptest.NewRequest(http.MethodGet, "/callback?"+query, nil))
	return w.Code
}

func TestCallbackStoresTokensOnce(t *testing.T) {
	s, db := newServer(t, http.StatusOK, `{"access_token":"access","refresh_token":"refresh","expires_in":3600}`)

	if code := callback(s, "code=abc&state=good"); code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	tokens, err := db.GetTokens(42)
	if err != nil || tokens == nil || tokens.AccessToken != "access" {
		t.Errorf("tokens = %+v, %v", tokens, err)
	}

	if code := callback(s, "code=abc&state=good"); code != http.StatusBadRequest {
		t.Errorf("second use of state: status = %d, want 400", code)
	}
}

func TestCallbackRejectsBadRequests(t *testing.T) {
	s, _ := newServer(t, http.StatusOK, `{"access_token":"access"}`)

	for _, query := range []string{"state=good", "code=abc", "code=abc&state=forged"} {
		if code := callback(s, query); code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", query, code)
		}
	}
}

func TestCallbackReportsRaindropFailure(t *testing.T) {
	s, db := newServer(t, http.StatusInternalServerError, "server is down")

	if code := callback(s, "code=abc&state=good"); code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", code)
	}
	if tokens, err := db.GetTokens(42); err != nil || tokens != nil {
		t.Errorf("tokens = %+v, %v; want nil, nil", tokens, err)
	}
}
