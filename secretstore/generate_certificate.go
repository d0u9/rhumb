package secretstore

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/d0u9/rhumb/confgen"
)

const (
	// certificateValidity is long because its clients hold the certificate
	// itself: replacing it means changing every one of them.
	certificateValidity = 3650 * 24 * time.Hour
	// certificateBackdate lets a machine whose clock is behind accept a
	// certificate made just now.
	certificateBackdate = time.Hour

	// commonNameLimit is the longest common name X.509 allows. A longer name
	// is among the certificate's DNS names alone, which is where it is read.
	commonNameLimit = 64

	privateKeyBlock  = "PRIVATE KEY"
	certificateBlock = "CERTIFICATE"
)

// generateCertificate makes a private key and a self-signed certificate. A key
// already there is kept and signs the new certificate, so a client that knows
// the server by its public key still does.
func generateCertificate(g generation) (map[string]string, error) {
	if _, ok := g.have[confgen.CertificateCert]; ok {
		return nil, errors.New("there is a certificate and no key: write its key beside it, or delete the certificate to make a new pair")
	}
	out := map[string]string{}
	keyText, ok := g.have[confgen.CertificateKey]
	if !ok {
		var err error
		if keyText, err = newPrivateKey(); err != nil {
			return nil, err
		}
		out[confgen.CertificateKey] = keyText
	}
	key, err := parsePrivateKey(keyText)
	if err != nil {
		return nil, err
	}
	out[confgen.CertificateCert], err = selfSign(key, g.Names(), g.now)
	return out, err
}

func newPrivateKey() (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: privateKeyBlock, Bytes: der})), nil
}

// parsePrivateKey reads a key's file. Its errors never quote the file.
func parsePrivateKey(text string) (crypto.Signer, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil || block.Type != privateKeyBlock {
		return nil, fmt.Errorf("the key is not a PEM %q block, which is PKCS #8", privateKeyBlock)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("the key is not a valid PKCS #8 private key")
	}
	key, ok := parsed.(crypto.Signer)
	if !ok {
		return nil, errors.New("the key cannot sign a certificate")
	}
	return key, nil
}

func selfSign(key crypto.Signer, names []string, now time.Time) (string, error) {
	if len(names) == 0 {
		return "", errors.New("a certificate needs a name")
	}
	template := &x509.Certificate{
		DNSNames:    names,
		NotBefore:   now.Add(-certificateBackdate),
		NotAfter:    now.Add(certificateValidity),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		// Not an authority: a leaked key signs for no other name.
		BasicConstraintsValid: true,
	}
	if len(names[0]) <= commonNameLimit {
		template.Subject = pkix.Name{CommonName: names[0]}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return "", fmt.Errorf("signing the certificate: %w", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: certificateBlock, Bytes: der})), nil
}
