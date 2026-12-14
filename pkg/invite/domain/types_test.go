package domain

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestInviteClaims_IsExpired(t *testing.T) {
	var nilClaims *InviteClaims
	if !nilClaims.IsExpired() {
		t.Error("expected nil InviteClaims to be expired")
	}

	zeroClaims := &InviteClaims{ID: "zero", Email: "a@example.com"}
	if !zeroClaims.IsExpired() {
		t.Error("expected zero ExpiresAt InviteClaims to be expired")
	}

	pastClaims := &InviteClaims{ExpiresAt: time.Now().UTC().Add(-time.Minute)}
	if !pastClaims.IsExpired() {
		t.Error("expected past ExpiresAt InviteClaims to be expired")
	}

	futureClaims := &InviteClaims{ExpiresAt: time.Now().UTC().Add(time.Minute)}
	if futureClaims.IsExpired() {
		t.Error("expected future ExpiresAt InviteClaims not to be expired")
	}
}

func TestValidateToken_ZeroExpiresAtRejected(t *testing.T) {
	secret := testSecret()
	payload, err := json.Marshal(InviteClaims{
		ID:       "zero-exp",
		Email:    "user@example.com",
		Scope:    "core",
		IssuedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payloadB64))
	sigB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	token := TokenPrefix + "." + payloadB64 + "." + sigB64

	if _, err := ValidateToken(token, secret); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("ValidateToken(zero ExpiresAt) err = %v, want ErrTokenExpired", err)
	}
}
