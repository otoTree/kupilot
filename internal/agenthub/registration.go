package agenthub

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

var ErrRegistrationToken = errors.New("invalid or expired agent registration token")

type RegistrationTokens struct {
	mu     sync.Mutex
	tokens map[string]time.Time
}

func NewRegistrationTokens() *RegistrationTokens {
	return &RegistrationTokens{tokens: map[string]time.Time{}}
}

func (r *RegistrationTokens) Issue(ttl time.Duration) (string, string, error) {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	token := hex.EncodeToString(buf)
	hash := sha256.Sum256([]byte(token))
	fingerprint := hex.EncodeToString(hash[:])
	r.mu.Lock()
	r.tokens[fingerprint] = time.Now().Add(ttl)
	r.mu.Unlock()
	return token, fingerprint, nil
}

func (r *RegistrationTokens) Consume(token string) error {
	token = strings.TrimSpace(token)
	hash := sha256.Sum256([]byte(token))
	fingerprint := hex.EncodeToString(hash[:])
	r.mu.Lock()
	defer r.mu.Unlock()
	expires, ok := r.tokens[fingerprint]
	if !ok || time.Now().After(expires) {
		return ErrRegistrationToken
	}
	delete(r.tokens, fingerprint)
	return nil
}
