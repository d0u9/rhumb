package render

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
)

// ageEncryptFunc encrypts plaintext under a passphrase, as an armored age
// file `age -d` opens by asking for that passphrase. The passphrase comes
// first, so a template can pipe the plaintext in.
//
// age draws a new salt and file key each time, so two renders of the same
// input differ. No error holds the passphrase or the plaintext.
func ageEncryptFunc(passphrase, plaintext string) (string, error) {
	switch {
	case passphrase == "":
		return "", errors.New("ageEncrypt: the passphrase is empty")
	case strings.ContainsAny(passphrase, "\r\n"):
		return "", errors.New("ageEncrypt: the passphrase holds a line break, which cannot be typed at a prompt")
	case plaintext == "":
		return "", errors.New("ageEncrypt: there is nothing to encrypt")
	}
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return "", fmt.Errorf("ageEncrypt: %w", err)
	}
	var out strings.Builder
	armored := armor.NewWriter(&out)
	w, err := age.Encrypt(armored, recipient)
	if err != nil {
		return "", fmt.Errorf("ageEncrypt: %w", err)
	}
	if _, err := io.WriteString(w, plaintext); err != nil {
		return "", fmt.Errorf("ageEncrypt: %w", err)
	}
	if err := w.Close(); err != nil {
		return "", fmt.Errorf("ageEncrypt: %w", err)
	}
	if err := armored.Close(); err != nil {
		return "", fmt.Errorf("ageEncrypt: %w", err)
	}
	return out.String(), nil
}
