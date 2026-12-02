// Package push sends end-to-end encrypted Web Push messages (RFC 8030, RFC 8291
// aes128gcm, RFC 8292 VAPID) using only the standard library.
package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	recordSize = 4096
	// MaxPayload is the largest plaintext that fits one 4096-byte record with
	// the 86-byte header, the delimiter byte and the 16-byte tag.
	MaxPayload = recordSize - 86 - 1 - 16
)

var b64 = base64.RawURLEncoding

// decodeB64 accepts base64url with or without padding.
func decodeB64(s string) ([]byte, error) {
	for len(s) > 0 && s[len(s)-1] == '=' {
		s = s[:len(s)-1]
	}
	return b64.DecodeString(s)
}

// Encrypt builds the aes128gcm request body for one subscription (p256dh and
// auth are the base64url values from PushSubscription.getKey()).
func Encrypt(payload []byte, p256dh, auth string) ([]byte, error) {
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return encrypt(payload, p256dh, auth, eph, salt)
}

// encrypt is Encrypt with the ephemeral key and salt injected for the RFC test vector.
func encrypt(payload []byte, p256dh, auth string, eph *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, errors.New("payload too large")
	}
	uaPubRaw, err := decodeB64(p256dh)
	if err != nil {
		return nil, errors.New("bad p256dh")
	}
	uaPub, err := ecdh.P256().NewPublicKey(uaPubRaw)
	if err != nil {
		return nil, errors.New("bad p256dh")
	}
	authSecret, err := decodeB64(auth)
	if err != nil || len(authSecret) != 16 {
		return nil, errors.New("bad auth secret")
	}
	shared, err := eph.ECDH(uaPub)
	if err != nil {
		return nil, fmt.Errorf("ecdh: %w", err)
	}
	asPub := eph.PublicKey().Bytes()

	keyInfo := append([]byte("WebPush: info\x00"), uaPubRaw...)
	keyInfo = append(keyInfo, asPub...)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain := append(append([]byte(nil), payload...), 0x02) // last (only) record
	body := make([]byte, 0, 86+len(plain)+16)
	body = append(body, salt...)
	body = binary.BigEndian.AppendUint32(body, recordSize)
	body = append(body, byte(len(asPub)))
	body = append(body, asPub...)
	return gcm.Seal(body, nonce, plain, nil), nil
}
