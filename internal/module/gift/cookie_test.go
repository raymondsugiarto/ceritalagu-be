package gift

import (
	"strings"
	"testing"
	"time"
)

func TestCookie_RoundTrip(t *testing.T) {
	s := NewCookieSigner("k", time.Hour)
	tok := s.Issue("g1", 2)
	id, v, err := s.Verify(tok)
	if err != nil || id != "g1" || v != 2 {
		t.Fatalf("Verify = (%q, %d, %v), want (g1, 2, nil)", id, v, err)
	}
}

func TestCookie_RejectsForged(t *testing.T) {
	s := NewCookieSigner("k", time.Hour)
	if _, _, err := s.Verify(s.Issue("g1", 1) + "x"); err == nil {
		t.Fatal("forged token accepted")
	}
}

func TestCookie_RejectsWrongKey(t *testing.T) {
	tok := NewCookieSigner("k", time.Hour).Issue("g1", 1)
	if _, _, err := NewCookieSigner("other", time.Hour).Verify(tok); err == nil {
		t.Fatal("token signed with another key accepted")
	}
}

func TestCookie_RejectsExpired(t *testing.T) {
	s := NewCookieSigner("k", -time.Second)
	if _, _, err := s.Verify(s.Issue("g1", 1)); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestCookie_PathIsScopedToGiftToken(t *testing.T) {
	if got := CookiePath("abc"); got != "/api/v1/gifts/abc" {
		t.Fatalf("CookiePath = %q", got)
	}
	if !strings.HasPrefix(CookiePath("abc"), "/api/v1/gifts/") {
		t.Fatal("cookie path not under gifts API")
	}
}
