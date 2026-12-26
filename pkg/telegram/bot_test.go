package telegram

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/iavianm/raindrop_go_bot/pkg/config"
	"github.com/iavianm/raindrop_go_bot/pkg/raindrop"
	"github.com/iavianm/raindrop_go_bot/pkg/storage"
)

const chatID = int64(42)

type fakeAPI struct {
	replies        []string
	links          []string
	refreshes      int
	raindropStatus int
	raindropBody   string
}

func (f *fakeAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}

	status, body := http.StatusOK, `{"ok":true,"result":{}}`
	switch {
	case strings.HasSuffix(r.URL.Path, "/sendMessage"):
		form, err := url.ParseQuery(string(raw))
		if err != nil {
			return nil, err
		}
		f.replies = append(f.replies, form.Get("text"))
	case r.URL.Host == "raindrop.io":
		f.refreshes++
		status, body = f.raindropStatus, f.raindropBody
	case r.URL.Host == "api.raindrop.io":
		var bookmark struct {
			Link string `json:"link"`
		}
		if err := json.Unmarshal(raw, &bookmark); err != nil {
			return nil, err
		}
		f.links = append(f.links, bookmark.Link)
		status, body = f.raindropStatus, f.raindropBody
	}

	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

func (f *fakeAPI) lastReply() string {
	if len(f.replies) == 0 {
		return ""
	}
	return f.replies[len(f.replies)-1]
}

func newBot(t *testing.T) (*Bot, *fakeAPI) {
	t.Helper()

	api := &fakeAPI{raindropStatus: http.StatusOK, raindropBody: `{"result":true}`}
	original := http.DefaultTransport
	http.DefaultTransport = api
	t.Cleanup(func() { http.DefaultTransport = original })

	tg, err := tgbotapi.NewBotAPIWithClient("token", tgbotapi.APIEndpoint, &http.Client{Transport: api})
	if err != nil {
		t.Fatalf("telegram: %v", err)
	}
	db, err := storage.New(filepath.Join(t.TempDir(), "bot.db"))
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	env := &config.ENV{RaindropClientID: "id", RaindropRedirectURI: "http://localhost:8080/callback"}
	return NewBot(tg, env, raindrop.New("id", "secret", env.RaindropRedirectURI), db), api
}

func authorize(t *testing.T, b *Bot, expiresIn int) {
	t.Helper()
	tokens := &raindrop.Tokens{AccessToken: "access", RefreshToken: "refresh", ExpiresIn: expiresIn}
	if err := b.storage.SaveTokens(chatID, tokens); err != nil {
		t.Fatalf("SaveTokens: %v", err)
	}
}

func message(text string) *tgbotapi.Message {
	m := &tgbotapi.Message{Text: text, Chat: &tgbotapi.Chat{ID: chatID}, From: &tgbotapi.User{UserName: "user"}}
	if strings.HasPrefix(text, "/") {
		m.Entities = []tgbotapi.MessageEntity{{Type: "bot_command", Length: len(text)}}
	}
	return m
}

func send(b *Bot, texts ...string) {
	updates := make(chan tgbotapi.Update, len(texts))
	for _, text := range texts {
		updates <- tgbotapi.Update{Message: message(text)}
	}
	close(updates)
	b.handleUpdates(updates)
}

func TestLinkIsSaved(t *testing.T) {
	b, api := newBot(t)
	authorize(t, b, 3600)

	send(b, "https://go.dev/doc")

	if len(api.links) != 1 || api.links[0] != "https://go.dev/doc" {
		t.Errorf("links = %v", api.links)
	}
	if api.lastReply() != "Saved to Raindrop." {
		t.Errorf("reply = %q", api.lastReply())
	}
	if api.refreshes != 0 {
		t.Errorf("refreshes = %d, want 0", api.refreshes)
	}
}

func TestMessagesThatAreNotSaved(t *testing.T) {
	b, api := newBot(t)

	send(b, "https://go.dev")
	if !strings.Contains(api.lastReply(), "not authorized") {
		t.Errorf("reply = %q", api.lastReply())
	}

	authorize(t, b, 3600)
	for _, text := range []string{"hello", "ftp://example.com"} {
		send(b, text)
		if !strings.Contains(api.lastReply(), "Please send me a link") {
			t.Errorf("%q: reply = %q", text, api.lastReply())
		}
	}
	if len(api.links) != 0 {
		t.Errorf("links = %v, want none", api.links)
	}
}

func TestBookmarkFailureIsReported(t *testing.T) {
	b, api := newBot(t)
	authorize(t, b, 3600)
	api.raindropStatus = http.StatusInternalServerError

	send(b, "https://go.dev")

	if !strings.Contains(api.lastReply(), "Couldn't save the link") {
		t.Errorf("reply = %q", api.lastReply())
	}
}

func TestExpiredTokenIsRefreshed(t *testing.T) {
	b, api := newBot(t)
	authorize(t, b, 60)
	api.raindropBody = `{"access_token":"new","expires_in":3600}`

	tokens, err := b.validTokens(chatID)
	if err != nil {
		t.Fatalf("validTokens: %v", err)
	}
	if tokens.AccessToken != "new" || tokens.RefreshToken != "refresh" {
		t.Errorf("tokens = %+v, want new access and old refresh token", tokens)
	}
	if api.refreshes != 1 {
		t.Errorf("refreshes = %d, want 1", api.refreshes)
	}
}

func TestBotSurvivesFailedRefresh(t *testing.T) {
	b, api := newBot(t)
	authorize(t, b, 60)
	api.raindropStatus = http.StatusInternalServerError

	send(b, "https://go.dev", "/status", "/help")

	if len(api.replies) != 3 {
		t.Fatalf("replies = %q, want 3", api.replies)
	}
	for _, reply := range api.replies[:2] {
		if !strings.Contains(reply, "Couldn't refresh your access") {
			t.Errorf("reply = %q", reply)
		}
	}
	if api.replies[2] != helpText {
		t.Errorf("reply = %q, want help", api.replies[2])
	}
}

func TestStartSendsLinkWithSavedState(t *testing.T) {
	b, api := newBot(t)

	send(b, "/start")

	link, err := url.Parse(api.lastReply())
	if err != nil || link.Host != "raindrop.io" || link.Path != "/oauth/authorize" {
		t.Fatalf("link = %q, %v", api.lastReply(), err)
	}
	query := link.Query()
	if query.Get("client_id") != "id" || query.Get("redirect_uri") != "http://localhost:8080/callback" {
		t.Errorf("query = %v", query)
	}
	if got, err := b.storage.PopState(query.Get("state")); err != nil || got != chatID {
		t.Errorf("PopState = %d, %v; want %d", got, err, chatID)
	}
}

func TestStatusAndLogout(t *testing.T) {
	b, api := newBot(t)
	authorize(t, b, 3600)

	send(b, "/status", "/logout", "/status", "/unknown")

	want := []string{"You are authorized", "logged out", "not authorized", "Unknown command"}
	if len(api.replies) != len(want) {
		t.Fatalf("replies = %q", api.replies)
	}
	for i, text := range want {
		if !strings.Contains(api.replies[i], text) {
			t.Errorf("reply #%d = %q, want %q", i+1, api.replies[i], text)
		}
	}
}
