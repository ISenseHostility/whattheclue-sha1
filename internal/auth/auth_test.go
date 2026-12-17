package auth

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Fatalf("hash is not Argon2id PHC format: %q", hash)
	}
	if strings.Contains(hash, "correct horse") {
		t.Fatal("hash contains the plaintext password")
	}
	if ok, rehash := VerifyPassword(hash, "correct horse battery staple"); !ok || rehash {
		t.Errorf("correct password: ok=%v rehash=%v", ok, rehash)
	}
	if ok, _ := VerifyPassword(hash, "correct horse battery stapler"); ok {
		t.Error("wrong password accepted")
	}
	other, _ := HashPassword("correct horse battery staple")
	if other == hash {
		t.Error("two hashes of the same password are identical (salt not random)")
	}
}

func TestVerifyPasswordRejectsMalformedHashes(t *testing.T) {
	for _, h := range []string{"", "plaintext", "$argon2id$", "$argon2id$v=19$m=65536,t=3,p=2$!!!$!!!", "$bcrypt$v=19$m=1,t=1,p=1$YQ$YQ", "$argon2id$v=19$m=4294967295,t=4294967295,p=255$YWFhYWFhYWE$YWFhYWFhYWE"} {
		if ok, _ := VerifyPassword(h, "whatever-password"); ok {
			t.Errorf("malformed hash %q verified", h)
		}
	}
	BurnPassword("does not panic")
}

func TestTokens(t *testing.T) {
	token, hash, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if !ValidTokenFormat(token) {
		t.Errorf("generated token %q fails its own format check", token)
	}
	if !bytes.Equal(hash, HashToken(token)) {
		t.Error("HashToken does not reproduce the stored hash")
	}
	if bytes.Contains(hash, []byte(token)) {
		t.Error("hash contains the token")
	}
	token2, _, _ := NewToken()
	if token == token2 {
		t.Error("tokens repeat")
	}
	for _, bad := range []string{"", "short", token + "!", strings.Repeat("a", 500), "../../etc/passwd"} {
		if ValidTokenFormat(bad) {
			t.Errorf("ValidTokenFormat(%q) = true", bad)
		}
	}
}

func TestCSRF(t *testing.T) {
	secret := strings.Repeat("k", 40)
	a := CSRFToken(secret, "session-a")
	if a == "" || a == CSRFToken(secret, "session-b") {
		t.Fatal("CSRF token is not bound to the session")
	}
	if a == CSRFToken(strings.Repeat("z", 40), "session-a") {
		t.Fatal("CSRF token is not bound to the secret")
	}
	if !VerifyCSRF(secret, "session-a", a) {
		t.Error("valid token rejected")
	}
	for _, bad := range []string{"", "x", a + "0", CSRFToken(secret, "session-b")} {
		if VerifyCSRF(secret, "session-a", bad) {
			t.Errorf("token %q accepted", bad)
		}
	}
	if strings.Contains(a, "session-a") {
		t.Error("CSRF token leaks the session token")
	}
}

func TestIPHashIsKeyedAndStable(t *testing.T) {
	h := IPHash("secret-one", "203.0.113.7")
	if h == "" || strings.Contains(h, "203.0.113.7") {
		t.Fatalf("hash = %q", h)
	}
	if h != IPHash("secret-one", "203.0.113.7") {
		t.Error("hash is not stable")
	}
	if h == IPHash("secret-two", "203.0.113.7") || h == IPHash("secret-one", "203.0.113.8") {
		t.Error("hash does not depend on both the secret and the address")
	}
}

func TestValidateUsername(t *testing.T) {
	good := []string{"abc", "Player_1", "a-b-c", "9lives", strings.Repeat("a", 20)}
	for _, name := range good {
		if err := ValidateUsername(name, false); err != nil {
			t.Errorf("ValidateUsername(%q) = %v", name, err)
		}
	}
	bad := []string{"", "ab", strings.Repeat("a", 21), "_lead", "-lead", "has space", "émile", "a@b", "<script>", "a\nb"}
	for _, name := range bad {
		if err := ValidateUsername(name, false); !errors.Is(err, ErrUsername) {
			t.Errorf("ValidateUsername(%q) = %v, want ErrUsername", name, err)
		}
	}
	for _, name := range []string{"admin", "Admin", "ROOT", "whattheclue", "guest"} {
		if err := ValidateUsername(name, false); !errors.Is(err, ErrReserved) {
			t.Errorf("ValidateUsername(%q) = %v, want ErrReserved", name, err)
		}
		if err := ValidateUsername(name, true); err != nil {
			t.Errorf("operator-created %q rejected: %v", name, err)
		}
	}
}

func TestNormalizeEmail(t *testing.T) {
	got, err := NormalizeEmail("  Ada.Lovelace@Example.ORG ")
	if err != nil || got != "ada.lovelace@example.org" {
		t.Errorf("got %q, %v", got, err)
	}
	bad := []string{"", "a@b", "no-at.example.org", "two@@example.org", "a b@example.org", "Name <a@example.org>", "a@example", "a@.example.org", "a@example.org.", "a@example.org\nBcc: x@example.org", strings.Repeat("a", 250) + "@example.org"}
	for _, e := range bad {
		if _, err := NormalizeEmail(e); !errors.Is(err, ErrEmail) {
			t.Errorf("NormalizeEmail(%q) err = %v, want ErrEmail", e, err)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	if err := ValidatePassword("a perfectly fine passphrase", "ada", "ada@example.org"); err != nil {
		t.Errorf("good password rejected: %v", err)
	}
	if err := ValidatePassword("ünïcödé-pass", "ada", ""); err != nil {
		t.Errorf("12-rune unicode password rejected: %v", err)
	}
	for _, p := range []string{"", "short", "123456789", strings.Repeat("x", 129)} {
		if err := ValidatePassword(p, "", ""); !errors.Is(err, ErrPassword) {
			t.Errorf("ValidatePassword(%q) = %v, want ErrPassword", p, err)
		}
	}
	for _, p := range []string{"password123", "PASSWORD123", "1234567890", "WhatTheClue1"} {
		if err := ValidatePassword(p, "", ""); !errors.Is(err, ErrCommon) {
			t.Errorf("ValidatePassword(%q) = %v, want ErrCommon", p, err)
		}
	}
	if err := ValidatePassword("ada.lovelace", "Ada.Lovelace", ""); !errors.Is(err, ErrCommon) {
		t.Errorf("password equal to username: %v", err)
	}
	if err := ValidatePassword("ada@example.org", "", "ada@example.org"); !errors.Is(err, ErrCommon) {
		t.Errorf("password equal to email: %v", err)
	}
}
