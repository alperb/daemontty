package secrets

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testBox(t *testing.T) *Box {
	t.Helper()
	b, err := NewBox(bytes.Repeat([]byte{7}, LENGTH_KEY_BYTES))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBoxRoundTripAndAAD(t *testing.T) {
	b := testBox(t)
	ct := b.Seal([]byte("s3cret"), []byte("env:1:DB_URL"))
	if bytes.Contains(ct, []byte("s3cret")) {
		t.Fatal("ciphertext contains plaintext")
	}
	pt, err := b.Open(ct, []byte("env:1:DB_URL"))
	if err != nil || string(pt) != "s3cret" {
		t.Fatalf("round trip: %q %v", pt, err)
	}
	// Moving a ciphertext to another app/key must fail authentication.
	if _, err := b.Open(ct, []byte("env:2:DB_URL")); err == nil {
		t.Fatal("expected AAD mismatch to fail")
	}
	ct[len(ct)-1] ^= 1
	if _, err := b.Open(ct, []byte("env:1:DB_URL")); err == nil {
		t.Fatal("expected tampered ciphertext to fail")
	}
}

func TestNewToken(t *testing.T) {
	p1, h1 := NewToken(PREFIX_TOKEN)
	p2, _ := NewToken(PREFIX_TOKEN)
	if !strings.HasPrefix(p1, PREFIX_TOKEN) || p1 == p2 {
		t.Fatalf("bad tokens %q %q", p1, p2)
	}
	if HashToken(p1) != h1 || strings.Contains(h1, p1) {
		t.Fatal("hash mismatch")
	}
}

func TestPassword(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "correct horse battery") || CheckPassword(h, "wrong horse battery") {
		t.Fatal("password check wrong")
	}
}

func TestLoadOrCreateKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "secret.key")
	k1, err := LoadOrCreateKey(p)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %v", st.Mode().Perm())
	}
	k2, err := LoadOrCreateKey(p)
	if err != nil || !bytes.Equal(k1, k2) {
		t.Fatal("key not stable across loads")
	}
}
