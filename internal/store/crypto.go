package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"strings"

	"golang.org/x/crypto/hkdf"
)

// Cipher 用 AES-GCM 加密账号密码等敏感字段。v2 起密钥通过 HKDF-SHA256 从主密钥派生
// （域分离盐 + info），旧密文仍用 SHA-256(主密钥) 派生密钥解密，保证历史数据兼容。
type Cipher struct {
	aead   cipher.AEAD // v2: HKDF 派生
	legacy cipher.AEAD // v1: SHA-256 派生（仅解密旧密文）
}

const cipherV2Prefix = "v2:"

func newGCM(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return aead
}

func hkdfKey(secret string) []byte {
	r := hkdf.New(sha256.New, []byte(secret), []byte("moormail-hkdf-salt-v2"), []byte("moormail-aes-gcm-v2"))
	key := make([]byte, 32)
	if _, err := io.ReadFull(r, key); err != nil {
		panic(err)
	}
	return key
}

func NewCipher(secret string) *Cipher {
	legacyKey := sha256.Sum256([]byte(secret))
	return &Cipher{
		aead:   newGCM(hkdfKey(secret)),
		legacy: newGCM(legacyKey[:]),
	}
}

func seal(aead cipher.AEAD, plain string) (string, error) {
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	out := aead.Seal(nonce, nonce, []byte(plain), nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

func open(aead cipher.AEAD, enc string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	ns := aead.NonceSize()
	if len(raw) < ns {
		return "", io.ErrUnexpectedEOF
	}
	nonce, ciphertext := raw[:ns], raw[ns:]
	plain, err := aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (c *Cipher) Encrypt(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	out, err := seal(c.aead, plain)
	if err != nil {
		return "", err
	}
	return cipherV2Prefix + out, nil
}

func (c *Cipher) Decrypt(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	if strings.HasPrefix(enc, cipherV2Prefix) {
		return open(c.aead, enc[len(cipherV2Prefix):])
	}
	// 旧密文：SHA-256(主密钥) 派生密钥解密
	return open(c.legacy, enc)
}

// DecryptOrRaw 尝试解密；失败则视为旧明文原样返回（向后兼容）。
func (c *Cipher) DecryptOrRaw(v string) string {
	if v == "" {
		return ""
	}
	if p, err := c.Decrypt(v); err == nil {
		return p
	}
	return v
}
