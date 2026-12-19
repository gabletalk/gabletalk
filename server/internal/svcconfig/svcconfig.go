// Package svcconfig seals third-party service credentials that the owner enters in the
// admin console. Secrets are AES-256-GCM encrypted under a subkey derived from
// APP_ENCRYPTION_KEY and the row they belong to, so ciphertext moved to another row does
// not decrypt. Plaintext secrets are never returned by the API; only Hint is shown.
package svcconfig

import (
	"encoding/json"
	"errors"

	"server/internal/auth"
)

// ErrUndecryptable means the stored secrets cannot be opened, usually because
// APP_ENCRYPTION_KEY changed. The owner has to enter the credentials again.
var ErrUndecryptable = errors.New("stored credentials cannot be decrypted; enter them again")

func subkey(master []byte, scope string) []byte {
	return auth.Derive(master, "service-secret:"+scope)
}

// Seal encrypts a set of secret fields for one scope (e.g. "smtp" or "storage:<id>").
func Seal(master []byte, scope string, secrets map[string]string) ([]byte, error) {
	if len(secrets) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(secrets)
	if err != nil {
		return nil, err
	}
	return auth.Encrypt(subkey(master, scope), b)
}

// Open reverses Seal. A nil input yields an empty map.
func Open(master []byte, scope string, sealed []byte) (map[string]string, error) {
	out := map[string]string{}
	if len(sealed) == 0 {
		return out, nil
	}
	b, err := auth.Decrypt(subkey(master, scope), sealed)
	if err != nil {
		return nil, ErrUndecryptable
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, ErrUndecryptable
	}
	return out, nil
}

// Hint is what the console shows for a stored secret: set or not, plus the last 4
// characters when the secret is long enough that this reveals little.
func Hint(v string) map[string]any {
	if v == "" {
		return map[string]any{"set": false, "hint": nil}
	}
	h := "••••"
	if r := []rune(v); len(r) >= 12 {
		h += string(r[len(r)-4:])
	}
	return map[string]any{"set": true, "hint": h}
}
