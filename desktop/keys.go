package main

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/zalando/go-keyring"
)

// keys keeps the passwords of servers in the system's own store: Credential
// Manager on Windows, the keychain on macOS, the Secret Service on Linux.
// They never go to a file of the client. dir keeps two clients with
// different data folders apart.
type keys struct{ dir string }

func (k keys) user(id string) string {
	sum := sha256.Sum256([]byte(k.dir))
	return id + "-" + hex.EncodeToString(sum[:4])
}

func (k keys) Get(id string) (string, error) { return keyring.Get("KMule", k.user(id)) }
func (k keys) Set(id, p string) error        { return keyring.Set("KMule", k.user(id), p) }
func (k keys) Delete(id string) error        { return keyring.Delete("KMule", k.user(id)) }
