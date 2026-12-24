package sessiontoken

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

func Hash(raw string) string {
	if raw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(raw))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func IsHash(value string) bool {
	if len(value) != 71 || !strings.HasPrefix(value, "sha256:") {
		return false
	}
	_, err := hex.DecodeString(value[7:])
	return err == nil
}

func PublicID(stored string) string {
	if stored == "" {
		return ""
	}
	if !IsHash(stored) {
		stored = Hash(stored)
	}
	sum := sha256.Sum256([]byte("komari-session-id:" + stored))
	return "sess_" + hex.EncodeToString(sum[:12])
}
