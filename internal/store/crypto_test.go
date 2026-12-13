package store

import "testing"

func TestCipherRoundTrip(t *testing.T) {
	c := NewCipher("test-master-key")
	for _, s := range []string{"", "simple", "中文密码 abc 123 !@#"} {
		enc, err := c.Encrypt(s)
		if err != nil {
			t.Fatalf("encrypt %q: %v", s, err)
		}
		if s != "" && enc == s {
			t.Fatalf("ciphertext equals plaintext for %q", s)
		}
		dec, err := c.Decrypt(enc)
		if err != nil {
			t.Fatalf("decrypt %q: %v", s, err)
		}
		if dec != s {
			t.Fatalf("roundtrip %q -> %q", s, dec)
		}
	}
}

func TestCipherWrongKey(t *testing.T) {
	a := NewCipher("key-a")
	b := NewCipher("key-b")
	enc, _ := a.Encrypt("secret-data")
	if _, err := b.Decrypt(enc); err == nil {
		t.Fatal("expected decrypt failure with wrong key")
	}
}
