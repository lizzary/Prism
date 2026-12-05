// Package access manages browser sessions and gallery-scoped MCP credentials.
package access

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const MinPassword = 4

func LockedStatus() map[string]any {
	return map[string]any{"locked": true, "password": map[string]int{"minLength": MinPassword}}
}

type Error struct{ code, field, message string }

func (e *Error) Error() string { return e.message }
func (e *Error) Code() string  { return e.code }
func (e *Error) Field() string { return e.field }

var (
	ErrWrongPassword = &Error{"wrongPassword", "password", "Incorrect password."}
	ErrTooShort      = &Error{"tooShort", "next", "Use at least four characters."}
	ErrUnauthorized  = &Error{"unauthorized", "", "Invalid credential."}
	ErrSetupDone     = &Error{"conflict", "", "Setup has already been completed."}
	errMalformed     = errors.New("invalid argon2id password encoding in config.toml")
)

type RateLimited struct{ RetryIn int }

func (e RateLimited) Error() string { return "Too many login attempts." }

func randomToken() string {
	var value [32]byte
	rand.Read(value[:])
	return base64.RawURLEncoding.EncodeToString(value[:])
}

func HashPassword(password string) (string, error) {
	if utf8.RuneCountInString(password) < MinPassword {
		return "", ErrTooShort
	}
	var salt [16]byte
	rand.Read(salt[:])
	hash := argon2.IDKey([]byte(password), salt[:], 3, 64*1024, 1, 32)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=1$%s$%s", b64.EncodeToString(salt[:]), b64.EncodeToString(hash)), nil
}

func CheckPassword(encoded, password string) error {
	if encoded == "" {
		return nil
	}
	fields := strings.Split(encoded, "$")
	if len(fields) != 6 || fields[0] != "" || fields[1] != "argon2id" || fields[2] != "v=19" {
		return errMalformed
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(fields[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || fields[3] != fmt.Sprintf("m=%d,t=%d,p=%d", m, t, p) || p == 0 || p > 16 || m < 8*uint32(p) || m > 256*1024 || t == 0 || t > 16 {
		return errMalformed
	}
	salt, err := base64.RawStdEncoding.DecodeString(fields[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return errMalformed
	}
	expected, err := base64.RawStdEncoding.DecodeString(fields[5])
	if err != nil || len(expected) != 32 {
		return errMalformed
	}
	actual := argon2.IDKey([]byte(password), salt, t, m, p, 32)
	if subtle.ConstantTimeCompare(actual, expected) != 1 {
		return ErrWrongPassword
	}
	return nil
}

type attempts struct {
	wrong int
	until time.Time
}

// Sessions is process-local. Only password verification takes a hash slot.
// Existing browser sessions and gallery requests remain usable during a login.
type Sessions struct {
	mu         sync.RWMutex
	tokens     map[string]bool
	attempts   map[string]attempts
	encoded    string
	generation uint64
	hashSlot   chan struct{}
	now        func() time.Time
}

func NewSessions() *Sessions {
	return &Sessions{hashSlot: make(chan struct{}, 1), now: time.Now}
}

func (s *Sessions) SetCredential(encoded string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.encoded != encoded {
		s.encoded = encoded
		s.generation++
		clear(s.tokens)
		clear(s.attempts)
	}
}

func (s *Sessions) Valid(token string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tokens[token]
}
func (s *Sessions) Lock() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.tokens)
	s.generation++
}
func (s *Sessions) Rotate(current, encoded string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.tokens[current] {
		current = randomToken()
	}
	s.tokens = map[string]bool{current: true}
	s.encoded = encoded
	s.generation++
	clear(s.attempts)
	return current
}
func (s *Sessions) Login(ctx context.Context, stopping <-chan struct{}, password, ip string) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-stopping:
		return "", context.Canceled
	case s.hashSlot <- struct{}{}:
	}
	defer func() { <-s.hashSlot }()
	s.mu.RLock()
	encoded, generation, attempt := s.encoded, s.generation, s.attempts[ip]
	s.mu.RUnlock()
	if encoded == "" {
		return "", nil
	}
	now := s.now()
	if now.Before(attempt.until) {
		return "", RateLimited{int((attempt.until.Sub(now) + time.Second - 1) / time.Second)}
	}
	err := CheckPassword(encoded, password)
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.generation {
		return "", ErrUnauthorized
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-stopping:
		return "", context.Canceled
	default:
	}
	if err != nil {
		if !errors.Is(err, ErrWrongPassword) {
			return "", err
		}
		attempt.wrong++
		if attempt.wrong >= 5 {
			attempt = attempts{until: s.now().Add(30 * time.Second)}
		}
		if s.attempts == nil {
			s.attempts = make(map[string]attempts)
		}
		s.attempts[ip] = attempt
		if now.Before(attempt.until) {
			return "", RateLimited{30}
		}
		return "", err
	}
	delete(s.attempts, ip)
	token := randomToken()
	if s.tokens == nil {
		s.tokens = make(map[string]bool)
	}
	s.tokens[token] = true
	return token, nil
}
