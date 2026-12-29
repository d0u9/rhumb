package engine

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/secretstore"
)

// CertificateProblems is what is wrong with each certificate in the store that
// the inventory implies: it or its key is no PEM file a program reads, the two
// are not a pair, or it lacks a name the instance has now. One
// made for more names serves as well. One
// that is not all there is reported as a missing secret instead. Nothing here
// replaces a certificate: whoever pins it has to learn of the new one.
func CertificateProblems(l Loaded, secrets SecretSource) []diag.Problem {
	var out []diag.Problem
	for _, held := range l.Derived.AllCertificates() {
		p := selfPath(held.Instance, held.Ref, confgen.CertificateCert)
		cause, err := certificateCause(secrets, p, l.Derived.CertificateNames(held.Instance))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			out = append(out, diag.FileProblem(p.String(), diag.ReadFailure(err)))
		case cause != "":
			out = append(out, diag.FileProblem(p.String(), cause))
		}
	}
	return out
}

// certificateCause is what is wrong with the certificate at cert, or empty. An
// error is a file that does not read.
func certificateCause(secrets SecretSource, cert secretstore.Path, names []string) (string, error) {
	key := cert
	key.Field = confgen.CertificateKey
	certText, err := secrets.Value(cert)
	if err != nil {
		return "", err
	}
	keyText, err := secrets.Value(key)
	if err != nil {
		return "", err
	}
	// The way a program loads the two. Its errors quote neither file.
	pair, err := tls.X509KeyPair([]byte(certText), []byte(keyText))
	if err != nil {
		return fmt.Sprintf("not a certificate its key beside it can serve: %v — write the right file, or delete the certificate, with its key only if that is the wrong one, and run secret sync", err), nil
	}
	lacks := slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		return pair.Leaf.VerifyHostname(name) == nil
	})
	if len(lacks) > 0 {
		return fmt.Sprintf("made for [%s] and not for [%s], where the instance is reached — delete it and run secret sync to sign a new one with the same key",
			strings.Join(pair.Leaf.DNSNames, ", "), strings.Join(lacks, ", ")), nil
	}
	return "", nil
}
