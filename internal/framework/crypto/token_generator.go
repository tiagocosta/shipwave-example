package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

type OpaqueTokenGenerator struct {
	byteLength uint
}

func NewOpaqueTokenGenerator(byteLength uint) *OpaqueTokenGenerator {
	if byteLength == 0 {
		byteLength = 32 // 256 bits by default
	}
	return &OpaqueTokenGenerator{byteLength: byteLength}
}

func (g *OpaqueTokenGenerator) Generate() (string, string, error) {
	bytes := make([]byte, g.byteLength)
	if _, err := rand.Read(bytes); err != nil {
		return "", "", err
	}
	raw := hex.EncodeToString(bytes)
	return raw, g.Hash(raw), nil
}

func (g *OpaqueTokenGenerator) Hash(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}
