package storage

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/iavianm/raindrop_go_bot/pkg/raindrop"
)

func openStorage(t *testing.T, path string) *Storage {
	t.Helper()

	s, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newStorage(t *testing.T) *Storage {
	t.Helper()
	return openStorage(t, filepath.Join(t.TempDir(), "bot.db"))
}

func TestStateWorksOnlyOnce(t *testing.T) {
	s := newStorage(t)
	if err := s.SaveState("state", 42); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	for i, want := range []int64{42, 0} {
		got, err := s.PopState("state")
		if err != nil {
			t.Fatalf("PopState #%d: %v", i+1, err)
		}
		if got != want {
			t.Errorf("PopState #%d = %d, want %d", i+1, got, want)
		}
	}
}

func TestPopUnknownState(t *testing.T) {
	s := newStorage(t)

	for _, state := range []string{"", "unknown"} {
		got, err := s.PopState(state)
		if err != nil || got != 0 {
			t.Errorf("PopState(%q) = %d, %v; want 0, nil", state, got, err)
		}
	}
}

func TestTokensAreKeptPerChat(t *testing.T) {
	s := newStorage(t)
	before := time.Now()
	if err := s.SaveTokens(1, &raindrop.Tokens{AccessToken: "one", RefreshToken: "r1", ExpiresIn: 3600}); err != nil {
		t.Fatalf("SaveTokens: %v", err)
	}
	if err := s.SaveTokens(-2, &raindrop.Tokens{AccessToken: "two", RefreshToken: "r2", ExpiresIn: 60}); err != nil {
		t.Fatalf("SaveTokens: %v", err)
	}

	got, err := s.GetTokens(1)
	if err != nil {
		t.Fatalf("GetTokens: %v", err)
	}
	if got.AccessToken != "one" || got.RefreshToken != "r1" {
		t.Errorf("tokens = %+v", got)
	}
	if left := got.ExpiresAt.Sub(before); left < time.Hour || left > time.Hour+time.Minute {
		t.Errorf("expires in %s, want about 1h", left)
	}

	if err := s.DeleteTokens(1); err != nil {
		t.Fatalf("DeleteTokens: %v", err)
	}
	if got, err := s.GetTokens(1); err != nil || got != nil {
		t.Errorf("after delete = %+v, %v; want nil, nil", got, err)
	}
	if got, err := s.GetTokens(-2); err != nil || got == nil || got.AccessToken != "two" {
		t.Errorf("other chat = %+v, %v", got, err)
	}
}

func TestTokensSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot.db")
	s := openStorage(t, path)
	if err := s.SaveTokens(1, &raindrop.Tokens{AccessToken: "one"}); err != nil {
		t.Fatalf("SaveTokens: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	got, err := openStorage(t, path).GetTokens(1)
	if err != nil || got == nil || got.AccessToken != "one" {
		t.Errorf("GetTokens = %+v, %v", got, err)
	}
}

func TestNewFailsOnBadPath(t *testing.T) {
	if _, err := New(filepath.Join(t.TempDir(), "missing", "bot.db")); err == nil {
		t.Error("want an error, got nil")
	}
}
