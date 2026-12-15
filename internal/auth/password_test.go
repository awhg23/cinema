package auth

import (
	"strings"
	"testing"
	"time"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=2,p=") {
		t.Fatalf("unexpected hash format: %s", hash)
	}
	ok, err := VerifyPassword(hash, "correct horse battery")
	if err != nil || !ok {
		t.Fatalf("verify valid password: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong password")
	if err != nil {
		t.Fatalf("verify wrong password: %v", err)
	}
	if ok {
		t.Fatal("wrong password accepted")
	}
}

func TestVerifyRejectsMalformedHash(t *testing.T) {
	for _, bad := range []string{
		"",
		"plaintext",
		"$argon2id$v=19$m=65536,t=2,p=1$onlyonepart",
		"$argon2i$v=19$m=65536,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=99999999,t=2,p=1$c2FsdA$aGFzaA",
	} {
		if _, err := VerifyPassword(bad, "x"); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestInviteCodeRoundTrip(t *testing.T) {
	code, err := NewInviteCode()
	if err != nil {
		t.Fatalf("new invite: %v", err)
	}
	if len(code) != 9 || code[4] != '-' {
		t.Fatalf("unexpected code shape: %q", code)
	}
	if NormalizeInviteCode(code) != strings.ReplaceAll(code, "-", "") {
		t.Fatalf("normalize mismatch: %q", NormalizeInviteCode(code))
	}
	if HashInviteCode(strings.ToLower(code)) != HashInviteCode(code) {
		t.Fatal("invite hash should ignore case and dashes")
	}
	if HashInviteCode(code) == HashInviteCode("AAAA-AAAA") {
		t.Fatal("distinct codes must not collide")
	}
}

func TestLimiterBurstAndRefill(t *testing.T) {
	l := NewLimiter(3, time.Second)
	now := time.Now()
	for i := 0; i < 3; i++ {
		if !l.Allow("ip", now) {
			t.Fatalf("request %d should pass", i+1)
		}
	}
	if l.Allow("ip", now) {
		t.Fatal("fourth request should be limited")
	}
	if !l.Allow("ip", now.Add(time.Second)) {
		t.Fatal("token should refill after one second")
	}
	if !l.Allow("other", now) {
		t.Fatal("different keys are independent")
	}
}
