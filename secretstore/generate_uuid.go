package secretstore

import (
	"uuid"

	"github.com/d0u9/rhumb/confgen"
)

func generateUUID(confgen.Secret) (string, error) { return uuid.NewV4().String(), nil }
