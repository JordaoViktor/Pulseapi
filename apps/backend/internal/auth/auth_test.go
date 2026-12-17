package auth

import "testing"

func TestPasswordHashVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	ok, err := VerifyPassword(hash, "correct horse battery staple")
	if err != nil || !ok {
		t.Fatalf("expected valid password: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong password entirely")
	if err != nil || ok {
		t.Fatalf("expected invalid password: ok=%v err=%v", ok, err)
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected short password rejected")
	}
	if _, err := VerifyPassword("not-a-hash", "x"); err == nil {
		t.Fatal("expected invalid hash format error")
	}
}

func TestSessionToken(t *testing.T) {
	raw, hash, err := NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 40 || len(hash) != 64 {
		t.Fatalf("unexpected token lengths: %d %d", len(raw), len(hash))
	}
	if HashToken(raw) != hash {
		t.Fatal("hash mismatch")
	}
	raw2, _, _ := NewSessionToken()
	if raw == raw2 {
		t.Fatal("tokens must be random")
	}
}
