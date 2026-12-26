package raindrop

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type recorded struct {
	url    string
	header http.Header
	body   map[string]any
}

func clientWithResponse(t *testing.T, status int, body string) (*Client, *recorded) {
	t.Helper()

	rec := &recorded{}
	c := New("id", "secret", "http://localhost:8080/callback")
	c.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		rec.url = r.URL.String()
		rec.header = r.Header
		if err := json.NewDecoder(r.Body).Decode(&rec.body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		return &http.Response{
			StatusCode: status,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	return c, rec
}

const tokensJSON = `{"access_token":"access","refresh_token":"refresh","expires_in":1209599,"token_type":"Bearer"}`

func TestAuthorizeSendsCodeAndReturnsTokens(t *testing.T) {
	c, rec := clientWithResponse(t, http.StatusOK, tokensJSON)

	tokens, err := c.Authorize("the-code")
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if tokens.AccessToken != "access" || tokens.RefreshToken != "refresh" || tokens.ExpiresIn != 1209599 {
		t.Errorf("tokens = %+v", tokens)
	}

	if rec.url != tokenURL {
		t.Errorf("url = %s, want %s", rec.url, tokenURL)
	}
	want := map[string]string{
		"grant_type":    "authorization_code",
		"code":          "the-code",
		"client_id":     "id",
		"client_secret": "secret",
		"redirect_uri":  "http://localhost:8080/callback",
	}
	for key, value := range want {
		if rec.body[key] != value {
			t.Errorf("%s = %v, want %s", key, rec.body[key], value)
		}
	}
}

func TestRefreshSendsRefreshToken(t *testing.T) {
	c, rec := clientWithResponse(t, http.StatusOK, tokensJSON)

	if _, err := c.Refresh("old-refresh"); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rec.body["grant_type"] != "refresh_token" || rec.body["refresh_token"] != "old-refresh" {
		t.Errorf("body = %v", rec.body)
	}
}

func TestTokenRequestsReturnErrors(t *testing.T) {
	calls := map[string]func(*Client) (*Tokens, error){
		"Authorize": func(c *Client) (*Tokens, error) { return c.Authorize("code") },
		"Refresh":   func(c *Client) (*Tokens, error) { return c.Refresh("refresh") },
	}
	responses := map[string]struct {
		status int
		body   string
	}{
		"server error": {http.StatusInternalServerError, "server is down"},
		"broken json":  {http.StatusOK, "<html>"},
		"empty token":  {http.StatusOK, `{"result":false,"errorMessage":"Incorrect code"}`},
	}

	for callName, call := range calls {
		for responseName, response := range responses {
			t.Run(callName+"/"+responseName, func(t *testing.T) {
				c, _ := clientWithResponse(t, response.status, response.body)

				tokens, err := call(c)
				if err == nil {
					t.Fatal("want an error, got nil")
				}
				if tokens != nil {
					t.Errorf("tokens = %+v, want nil", tokens)
				}
			})
		}
	}
}

func TestAddBookmarkSendsLink(t *testing.T) {
	c, rec := clientWithResponse(t, http.StatusOK, `{"result":true}`)

	if err := c.AddBookmark("access", "https://go.dev"); err != nil {
		t.Fatalf("AddBookmark: %v", err)
	}
	if rec.url != createBookmarkURL {
		t.Errorf("url = %s, want %s", rec.url, createBookmarkURL)
	}
	if got := rec.header.Get("Authorization"); got != "Bearer access" {
		t.Errorf("Authorization = %q", got)
	}
	if rec.body["link"] != "https://go.dev" {
		t.Errorf("link = %v", rec.body["link"])
	}
	if _, ok := rec.body["pleaseParse"]; !ok {
		t.Error("pleaseParse is missing")
	}
}

func TestAddBookmarkReturnsErrors(t *testing.T) {
	c, _ := clientWithResponse(t, http.StatusUnauthorized, "bad token")
	if err := c.AddBookmark("access", "https://go.dev"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("err = %v, want status 401", err)
	}

	offline := errors.New("offline")
	c.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, offline })
	if err := c.AddBookmark("access", "https://go.dev"); !errors.Is(err, offline) {
		t.Errorf("err = %v, want %v", err, offline)
	}
}
