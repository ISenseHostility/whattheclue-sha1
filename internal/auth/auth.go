// Package auth contains the security primitives for accounts: Argon2id
// password hashing, opaque random tokens, CSRF tokens and input validation.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters (OWASP password storage recommendation: 19 MiB, t=2, p=1).
const (
	argonMemoryKiB = 19 * 1024
	argonTime      = 2
	argonThreads   = 1
	argonKeyLen    = 32
	argonSaltLen   = 16
)

// hashSlots bounds concurrent hashing so a burst of logins cannot exhaust memory.
var hashSlots = make(chan struct{}, 4)

func argon(password string, salt []byte, memory, time uint32, threads uint8, keyLen uint32) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey([]byte(password), salt, time, memory, threads, keyLen)
}

// HashPassword returns a PHC-formatted Argon2id hash.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon(password, salt, argonMemoryKiB, argonTime, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemoryKiB, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword checks a password against a stored hash in constant time.
// needsRehash is true when the hash uses weaker parameters than the current ones.
func VerifyPassword(encoded, password string) (ok, needsRehash bool) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, false
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, false
	}
	var memory, time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return false, false
	}
	// Refuse absurd parameters from a corrupted row instead of allocating for them.
	if memory < 8*1024 || memory > 1024*1024 || time < 1 || time > 10 || threads < 1 || threads > 8 {
		return false, false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return false, false
	}
	got := argon(password, salt, memory, time, threads, uint32(len(want)))
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return false, false
	}
	return true, memory < argonMemoryKiB || time < argonTime
}

// dummyHash is verified against when no account exists, so that login takes
// the same time whether or not the username is known.
var dummyHash, _ = HashPassword("whattheclue-dummy-password")

// BurnPassword spends the time of a real verification without a real account.
func BurnPassword(password string) { VerifyPassword(dummyHash, password) }

// NewToken returns a random URL-safe token and the hash to store for it.
func NewToken() (token string, hash []byte, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, HashToken(token), nil
}

// HashToken returns the SHA-256 of a token. Only hashes are stored, so a
// database leak does not reveal usable session or reset tokens.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// ValidTokenFormat cheaply rejects strings that cannot be a token.
func ValidTokenFormat(token string) bool {
	if len(token) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil
}

// CSRFToken derives the CSRF token bound to a session token.
func CSRFToken(secret, sessionToken string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("csrf:" + sessionToken))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyCSRF checks a presented CSRF token in constant time.
func VerifyCSRF(secret, sessionToken, presented string) bool {
	want := CSRFToken(secret, sessionToken)
	return subtle.ConstantTimeCompare([]byte(want), []byte(presented)) == 1
}

// IPHash returns a keyed hash of an IP address for abuse correlation without
// storing the address itself.
func IPHash(secret, ip string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("ip:" + ip))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:12])
}

// Validation errors carry a message that is safe to show to the user.
var (
	ErrUsername = errors.New("Usernames are 3–20 characters: letters, numbers, underscores and hyphens, starting with a letter or number.")
	ErrReserved = errors.New("That username is not available.")
	ErrEmail    = errors.New("Please enter a valid email address.")
	ErrPassword = errors.New("Passwords must be 10–128 characters long.")
	ErrCommon   = errors.New("That password is too common. Please choose a different one.")
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{2,19}$`)

var reservedNames = map[string]bool{
	"admin": true, "administrator": true, "root": true, "system": true, "support": true, "moderator": true, "mod": true,
	"whattheclue": true, "official": true, "staff": true, "guest": true, "anonymous": true, "null": true, "undefined": true,
	"api": true, "www": true, "help": true, "security": true, "me": true, "you": true,
}

// ValidateUsername checks the format of a username. allowReserved is used for
// operator-created administrators.
func ValidateUsername(name string, allowReserved bool) error {
	if !usernameRe.MatchString(name) {
		return ErrUsername
	}
	if !allowReserved && reservedNames[strings.ToLower(name)] {
		return ErrReserved
	}
	return nil
}

// NormalizeEmail validates an address and returns it trimmed and lower-cased.
func NormalizeEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if len(email) < 6 || len(email) > 254 || strings.ContainsAny(email, " \t\r\n<>\"") {
		return "", ErrEmail
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return "", ErrEmail
	}
	at := strings.LastIndex(email, "@")
	domain := email[at+1:]
	if at < 1 || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", ErrEmail
	}
	return strings.ToLower(email), nil
}

var commonPasswords = map[string]bool{
	"password123": true, "1234567890": true, "12345678910": true, "qwertyuiop": true, "passwordpassword": true,
	"iloveyou123": true, "1q2w3e4r5t": true, "qwerty12345": true, "0123456789": true, "0987654321": true,
	"letmein12345": true, "welcome12345": true, "administrator": true, "password1234": true, "1111111111": true,
	"whattheclue": true, "whattheclue1": true, "abcdefghij": true, "aaaaaaaaaa": true, "1234567891": true,
}

// ValidatePassword enforces length (not composition rules) and rejects a few
// extremely common passwords and passwords equal to the username or email.
func ValidatePassword(password, username, email string) error {
	n := utf8.RuneCountInString(password)
	if n < 10 || n > 128 || len(password) > 512 {
		return ErrPassword
	}
	lower := strings.ToLower(password)
	if commonPasswords[lower] || (username != "" && lower == strings.ToLower(username)) || (email != "" && lower == strings.ToLower(email)) {
		return ErrCommon
	}
	return nil
}
