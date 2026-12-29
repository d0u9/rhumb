package secretstore

import (
	"crypto/rand"
	"encoding/base64"

	"github.com/d0u9/rhumb/confgen"
)

func generateBase64(secret confgen.Secret) (string, error) {
	buf := make([]byte, secret.Bytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf), nil
}
