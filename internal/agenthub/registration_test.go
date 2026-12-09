package agenthub

import (
	"testing"
	"time"
)

func TestRegistrationTokenIsOneTimeAndExpires(t *testing.T) {
	manager := NewRegistrationTokens()
	token, _, err := manager.Issue(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Consume(token); err != nil {
		t.Fatal(err)
	}
	if err := manager.Consume(token); err != ErrRegistrationToken {
		t.Fatalf("expected one-time rejection, got %v", err)
	}
	expired, _, err := manager.Issue(time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := manager.Consume(expired); err != ErrRegistrationToken {
		t.Fatalf("expected expiry rejection, got %v", err)
	}
}
