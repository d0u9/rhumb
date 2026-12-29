package render

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

// certFingerprintFunc is the SHA-256 of a PEM certificate, as pairs of
// uppercase hexadecimal digits joined by colons, for a client that pins the
// certificate itself.
func certFingerprintFunc(text string) (string, error) {
	cert, err := parseCertificate(text)
	if err != nil {
		return "", fmt.Errorf("certFingerprint: %w", err)
	}
	sum := sha256.Sum256(cert.Raw)
	return strings.ReplaceAll(fmt.Sprintf("% X", sum), " ", ":"), nil
}

// certPublicKeyPinFunc is the SHA-256 of a PEM certificate's public key in
// base64, for a client that pins the key. It outlives a certificate signed
// again with the same key.
func certPublicKeyPinFunc(text string) (string, error) {
	cert, err := parseCertificate(text)
	if err != nil {
		return "", fmt.Errorf("certPublicKeyPin: %w", err)
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:]), nil
}

// parseCertificate reads the first certificate of a PEM text, which in a chain
// is the server's own. Its errors never quote the text: it may be a key passed
// by mistake.
func parseCertificate(text string) (*x509.Certificate, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("the text is not a PEM certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the certificate does not parse: %w", err)
	}
	return cert, nil
}
