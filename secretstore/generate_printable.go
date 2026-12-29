package secretstore

import (
	"cmp"
	"crypto/rand"
	"math/big"
	"strings"

	"github.com/d0u9/rhumb/confgen"
)

// printableLength is how long a printable value is whose shape gives no bytes.
const printableLength = 32

const printableAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

func generatePrintable(secret confgen.Secret) (string, error) {
	length := cmp.Or(secret.Bytes, printableLength)
	var b strings.Builder
	for range length {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(printableAlphabet))))
		if err != nil {
			return "", err
		}
		b.WriteByte(printableAlphabet[n.Int64()])
	}
	return b.String(), nil
}
