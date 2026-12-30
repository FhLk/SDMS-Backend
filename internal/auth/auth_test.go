package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const testJWTSecret = "0123456789abcdef0123456789abcdef"

func TestSessionConfiguration(t *testing.T) {
	for _, secret := range []string{"", strings.Repeat(" ", 32), testJWTSecret[:31]} {
		if _, err := New(nil, time.Hour, secret); err == nil {
			t.Fatal("missing or short JWT_SECRET accepted")
		}
	}
	if _, err := New(nil, time.Millisecond, testJWTSecret); err == nil {
		t.Fatal("subsecond session TTL accepted")
	}
}

func TestSessionJWT(t *testing.T) {
	s, err := New(nil, time.Hour, testJWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	s.now = func() time.Time { return now }
	userID, sessionID := uuid.New(), uuid.New()
	schoolID := uuid.New()
	raw, err := s.signSession(userID, sessionID, schoolID, now, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := s.verifySession(raw)
	wantHash := sha256.Sum256([]byte(raw))
	if err != nil || identity.SchoolID != schoolID || identity.UserID != userID || identity.ID != sessionID || identity.TokenHash != hex.EncodeToString(wantHash[:]) {
		t.Fatalf("JWT did not match the session: %v", err)
	}
	now = now.Add(time.Hour)
	if _, err := s.CurrentUser(t.Context(), raw); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("JWT at expiry: %v", err)
	}
}

func TestInvalidJWTRejectedBeforeDatabaseLookup(t *testing.T) {
	s, err := New(nil, time.Hour, testJWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	valid := jwt.RegisteredClaims{
		Issuer: sessionIssuer, Audience: jwt.ClaimStrings{sessionAudience},
		Subject: uuid.NewString(), ID: uuid.NewString(),
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
	}
	reject := func(t *testing.T, raw string) {
		t.Helper()
		if _, err := s.CurrentUser(t.Context(), raw); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("CurrentUser error = %v", err)
		}
		if err := s.Logout(t.Context(), raw); err != nil {
			t.Fatalf("Logout error = %v", err)
		}
	}
	reject(t, "")
	reject(t, "legacy-session-token")
	legacy, err := jwt.NewWithClaims(jwt.SigningMethodHS256, valid).SignedString(s.signingKey)
	if err != nil {
		t.Fatal(err)
	}
	reject(t, legacy)
	for name, change := range map[string]func(*jwt.RegisteredClaims){
		"wrong issuer":      func(c *jwt.RegisteredClaims) { c.Issuer = "other" },
		"wrong audience":    func(c *jwt.RegisteredClaims) { c.Audience = jwt.ClaimStrings{"other"} },
		"missing expiry":    func(c *jwt.RegisteredClaims) { c.ExpiresAt = nil },
		"missing issued at": func(c *jwt.RegisteredClaims) { c.IssuedAt = nil },
		"future issued at":  func(c *jwt.RegisteredClaims) { c.IssuedAt = jwt.NewNumericDate(now.Add(time.Minute)) },
		"invalid subject":   func(c *jwt.RegisteredClaims) { c.Subject = "invalid" },
		"empty session ID":  func(c *jwt.RegisteredClaims) { c.ID = uuid.Nil.String() },
	} {
		t.Run(name, func(t *testing.T) {
			claims := valid
			change(&claims)
			raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, sessionClaims{RegisteredClaims: claims, SchoolID: uuid.New()}).SignedString(s.signingKey)
			if err != nil {
				t.Fatal(err)
			}
			reject(t, raw)
		})
	}
	for _, tc := range []struct {
		method jwt.SigningMethod
		key    []byte
	}{
		{jwt.SigningMethodHS384, s.signingKey},
		{jwt.SigningMethodHS256, []byte(strings.Repeat("x", 32))},
	} {
		raw, err := jwt.NewWithClaims(tc.method, sessionClaims{RegisteredClaims: valid, SchoolID: uuid.New()}).SignedString(tc.key)
		if err != nil {
			t.Fatal(err)
		}
		reject(t, raw)
	}
}

func TestTruncateUsesCharacters(t *testing.T) {
	if got, want := truncate("กขคง", 3), "กขค"; got != want {
		t.Fatalf("truncate() = %q, want %q", got, want)
	}
}
