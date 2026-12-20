package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
)

const natCacheMinimum = "1.1.2"
const natCacheVersion = "hole-nat-cache-v1"

type natCacheClaim struct {
	Key       []byte `json:"key"`
	Signature []byte `json:"signature"`
}

type natCacheNotice struct {
	TTL       int    `json:"ttl"`
	Revision  string `json:"revision,omitempty"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
	Sealed    []byte `json:"sealed,omitempty"`
}

type natPunchSuccess struct {
	Round    int    `json:"round"`
	Trial    int    `json:"trial"`
	Revision string `json:"revision,omitempty"`
	Sealed   []byte `json:"sealed,omitempty"`
}

// The host may keep the master HMAC key non-exportable (Android Keystore).
type cacheKeyProvider interface {
	NATCacheKey(scope string) ([]byte, error)
}

type natCacheSeed struct {
	once sync.Once
	key  [32]byte
}

type natCacheIdentity struct {
	sign     ed25519.PrivateKey
	seal     cipher.AEAD
	pairSeal cipher.AEAD
}

func (s *natCacheSeed) identity(r Request, platform Platform, device DevicePlatform) *natCacheIdentity {
	scope, _ := json.Marshal([]string{natCacheVersion, r.ServerURL, r.Config.Room})
	var secret []byte
	if host, ok := platform.(cacheKeyProvider); ok {
		if key, err := host.NATCacheKey(base64.StdEncoding.EncodeToString(scope)); err == nil {
			secret = key
		}
	}
	if len(secret) != 32 {
		s.once.Do(func() {
			if _, mobile := platform.(cacheKeyProvider); !mobile {
				if seed := loadNATCacheSeed(device); len(seed) == 32 {
					copy(s.key[:], seed)
					return
				}
			}
			// Read-only hosts retain their cache identity for this Engine.
			rand.Read(s.key[:])
		})
		mac := hmac.New(sha256.New, s.key[:])
		mac.Write(scope)
		secret = mac.Sum(nil)
	}
	sign, _ := hkdf.Key(sha256.New, secret, nil, natCacheVersion+"/claim", 32)
	key, _ := hkdf.Key(sha256.New, secret, nil, natCacheVersion+"/seal", 32)
	block, _ := aes.NewCipher(key)
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil
	}
	pairKey, _ := hkdf.Key(sha256.New, secret, nil, pairCacheVersion+"/seal", 32)
	pairBlock, _ := aes.NewCipher(pairKey)
	pairAEAD, err := cipher.NewGCMWithRandomNonce(pairBlock)
	if err != nil {
		return nil
	}
	return &natCacheIdentity{sign: ed25519.NewKeyFromSeed(sign), seal: aead, pairSeal: pairAEAD}
}

func (id *natCacheIdentity) claim(join iceSignalMessage, nonce string) *natCacheClaim {
	if id == nil {
		return nil
	}
	body := strings.Join([]string{natCacheVersion, nonce, base64.StdEncoding.EncodeToString([]byte(join.Room)),
		join.DeviceName, join.RuntimeID, join.CertFingerprint, join.Declaration.ID}, "\n")
	return &natCacheClaim{Key: id.sign.Public().(ed25519.PublicKey), Signature: ed25519.Sign(id.sign, []byte(body))}
}
