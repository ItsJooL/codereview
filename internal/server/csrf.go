package server

import (
	"crypto/rand"
	"encoding/hex"
)

// GenerateToken creates a random CSRF token.
func GenerateToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}
