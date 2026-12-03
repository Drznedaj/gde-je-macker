package push

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"
)

// jwtLifetime is below the 12 h cap of RFC 8292 so clock skew cannot push exp over it.
const jwtLifetime = 11 * time.Hour

// Keys is a VAPID application server key pair in the encoding browsers use:
// base64url of the 65-byte uncompressed public point and of the 32-byte scalar.
type Keys struct {
	Public, Private string
}

// GenerateKeys creates a new VAPID key pair.
func GenerateKeys() (Keys, error) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return Keys{}, err
	}
	return Keys{Public: b64.EncodeToString(k.PublicKey().Bytes()), Private: b64.EncodeToString(k.Bytes())}, nil
}

// ParseKeys checks that both halves decode and belong together, and returns the signing key.
func ParseKeys(k Keys) (*ecdsa.PrivateKey, error) {
	priv, err := decodeB64(k.Private)
	if err != nil || len(priv) != 32 {
		return nil, errors.New("VAPID private key must be 32 bytes, base64url")
	}
	pub, err := decodeB64(k.Public)
	if err != nil || len(pub) != 65 {
		return nil, errors.New("VAPID public key must be 65 bytes, base64url")
	}
	e, err := ecdh.P256().NewPrivateKey(priv)
	if err != nil {
		return nil, errors.New("VAPID private key is not a valid P-256 scalar")
	}
	pk := e.PublicKey().Bytes()
	if string(pk) != string(pub) {
		return nil, errors.New("VAPID public key does not match the private key")
	}
	out := &ecdsa.PrivateKey{D: new(big.Int).SetBytes(priv)}
	out.Curve = elliptic.P256()
	out.X = new(big.Int).SetBytes(pk[1:33])
	out.Y = new(big.Int).SetBytes(pk[33:])
	return out, nil
}

// signer builds and caches VAPID JWTs per audience (RFC 8292).
type signer struct {
	key     *ecdsa.PrivateKey
	pub     string
	subject string
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]cachedJWT
}

type cachedJWT struct {
	token string
	exp   time.Time
}

func newSigner(k Keys, subject string, now func() time.Time) (*signer, error) {
	key, err := ParseKeys(k)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(subject, "https:") && !strings.HasPrefix(subject, "mailto:") {
		return nil, errors.New("VAPID subject must be an https: or mailto: URL")
	}
	return &signer{key: key, pub: k.Public, subject: subject, now: now, cache: map[string]cachedJWT{}}, nil
}

// authorization returns the Authorization header value for a push service origin.
// A token is reused until one hour of its life is left.
func (s *signer) authorization(aud string) (string, error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cache[aud]
	if !ok || now.After(c.exp.Add(-time.Hour)) {
		exp := now.Add(jwtLifetime)
		tok, err := s.sign(aud, exp)
		if err != nil {
			return "", err
		}
		if len(s.cache) > 64 {
			s.cache = map[string]cachedJWT{}
		}
		c = cachedJWT{tok, exp}
		s.cache[aud] = c
	}
	return "vapid t=" + c.token + ", k=" + s.pub, nil
}

func (s *signer) sign(aud string, exp time.Time) (string, error) {
	hdr, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	claims, _ := json.Marshal(map[string]any{"aud": aud, "exp": exp.Unix(), "sub": s.subject})
	input := b64.EncodeToString(hdr) + "." + b64.EncodeToString(claims)
	h := sha256.Sum256([]byte(input))
	r, ss, err := ecdsa.Sign(rand.Reader, s.key, h[:])
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	ss.FillBytes(sig[32:])
	return input + "." + b64.EncodeToString(sig), nil
}
