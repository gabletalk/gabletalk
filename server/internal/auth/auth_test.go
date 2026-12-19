package auth

import "testing"

func TestPasswordHashAndVerify(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword("correct horse battery", h) || VerifyPassword("wrong", h) {
		t.Fatal("verify mismatch")
	}
	if a, b := RandomPassword(), RandomPassword(); a == b {
		t.Fatal("random passwords must differ")
	}
}

func TestEncryptDecryptAndToken(t *testing.T) {
	key := make([]byte, 32)
	ct, err := Encrypt(key, []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	pt, err := Decrypt(key, ct)
	if err != nil || string(pt) != "secret" {
		t.Fatalf("roundtrip: %v %q", err, pt)
	}
	if func() bool { a, b := NewToken(), NewToken(); return a == b }() {
		t.Fatal("token helpers")
	}
}
