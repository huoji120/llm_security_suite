//go:build !windows

package desk

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io/fs"
)

// The data directory is private to the local management process. Only create
// a new wrapping key on write; never replace one when reading a backup.
func (a *App) protectClientPassword(data, tag []byte, decrypt bool) ([]byte, error) {
	const name = ".client-password-key"
	key, err := a.memoryRoot.ReadFile(name)
	if !decrypt && errors.Is(err, fs.ErrNotExist) {
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		err = a.memoryRoot.WriteFile(name, key, 0600)
	}
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	if decrypt {
		return g.Open(nil, nil, data, tag)
	}
	return g.Seal(nil, nil, data, tag), nil
}
