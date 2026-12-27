package render

import (
	"errors"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

// bcryptFunc is the bcrypt hash of a password, at the library's default cost,
// for a program that checks a password without holding it.
//
// bcrypt draws a new salt each time, so two renders of the same input differ.
// It reads no more than 72 bytes, and the library refuses a longer password
// rather than hash a part of it. No error holds the password.
func bcryptFunc(password string) (string, error) {
	if password == "" {
		return "", errors.New("bcrypt: the password is empty")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hashing a password: %w", err)
	}
	return string(hash), nil
}
