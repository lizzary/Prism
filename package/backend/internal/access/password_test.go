package access

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLoginLimiterUsesSourceAndResetsAfterWait(t *testing.T) {
	if _, err := HashPassword("三星光"); !errors.Is(err, ErrTooShort) {
		t.Fatal("password length must count characters")
	}
	encoded, err := HashPassword("一二三四")
	if err != nil {
		t.Fatal(err)
	}
	sessions := NewSessions()
	sessions.SetCredential(encoded)
	now := time.Unix(100, 0)
	sessions.now = func() time.Time { return now }
	login := func(password, ip string) (string, error) { return sessions.Login(t.Context(), nil, password, ip) }
	for range 4 {
		if _, err = login("incorrect", "a"); !errors.Is(err, ErrWrongPassword) {
			t.Fatal(err)
		}
	}
	var limited RateLimited
	if _, err = login("incorrect", "a"); !errors.As(err, &limited) || limited.RetryIn != 30 {
		t.Fatal(err)
	}
	now = now.Add(29500 * time.Millisecond)
	if _, err = login("一二三四", "a"); !errors.As(err, &limited) || limited.RetryIn != 1 {
		t.Fatal(err)
	}
	first, err := login("一二三四", "b")
	if err != nil || !sessions.Valid(first) {
		t.Fatal(err)
	}
	now = now.Add(500 * time.Millisecond)
	second, err := login("一二三四", "a")
	if err != nil || !sessions.Valid(second) {
		t.Fatal(err)
	}
	if kept := sessions.Rotate(first, encoded); kept != first || sessions.Valid(second) {
		t.Fatal("password rotation retained another session")
	}
	sessions.Lock()
	if sessions.Valid(first) {
		t.Fatal("locked session survived")
	}
}

func TestPendingLoginCannotSurviveLockOrHoldUpShutdown(t *testing.T) {
	encoded, err := HashPassword("correct")
	if err != nil {
		t.Fatal(err)
	}
	sessions := NewSessions()
	existing := sessions.Rotate("", encoded)
	started, proceed := make(chan struct{}), make(chan struct{})
	sessions.now = func() time.Time { close(started); <-proceed; return time.Now() }
	first := make(chan error, 1)
	go func() { _, err := sessions.Login(t.Context(), nil, "correct", "first"); first <- err }()
	<-started
	if !sessions.Valid(existing) {
		t.Fatal("existing session became invalid during verification")
	}
	sessions.Lock()
	stopping := make(chan struct{})
	close(stopping)
	_, err = sessions.Login(t.Context(), stopping, "correct", "queued")
	close(proceed)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("queued verification on shutdown: %v", err)
	}
	if err := <-first; !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("verification survived lock: %v", err)
	}
}
