package confgen

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The values Secret.Kind may take. An omitted kind is KindPrintable.
const (
	// KindPrintable is a random string of letters and digits.
	KindPrintable = "printable"
	// KindBase64 is random bytes in base64.
	KindBase64 = "base64"
	// KindUUID is a random UUID, version 4.
	KindUUID = "uuid"
	// KindOpaque is the one kind rhumb never generates: a private key, a
	// certificate chain, a vendor's keyfile. Its path is implied like any
	// other, so sync reports it missing until someone writes it, and sync never
	// invents a value nothing but a certificate authority can produce.
	KindOpaque = "opaque"
	// KindCertificate is a private key and the self-signed certificate made
	// with it, in one file each: CertificateKey and CertificateCert.
	KindCertificate = "certificate"
)

// The files of a KindCertificate credential.
const (
	CertificateKey  = "key"
	CertificateCert = "cert"
)

// Secret is the shape of one secret value.
type Secret struct {
	// Kind is the value's format: one of SecretKinds, or empty for
	// KindPrintable.
	Kind string `yaml:"kind"`
	// Bytes is the value's length before encoding. A printable value has no
	// encoding, so there it is the number of characters.
	Bytes int `yaml:"bytes"`
}

// bytesRule says what a kind makes of Secret.Bytes.
type bytesRule int

const (
	bytesRefused bytesRule = iota
	bytesOptional
	bytesRequired
)

// secretKind is what a manifest may write for one kind, and whether rhumb
// generates its value. How it does is secretstore's.
type secretKind struct {
	bytes     bytesRule
	generated bool
	// files are the files the kind makes together, in the order they are
	// written: each is made from those before it. Empty means the value is
	// one file.
	files []string
}

// secretKinds is the only list of the kinds.
var secretKinds = map[string]secretKind{
	KindPrintable:   {bytes: bytesOptional, generated: true},
	KindBase64:      {bytes: bytesRequired, generated: true},
	KindUUID:        {bytes: bytesRefused, generated: true},
	KindOpaque:      {bytes: bytesRefused},
	KindCertificate: {bytes: bytesRefused, generated: true, files: []string{CertificateKey, CertificateCert}},
}

// SecretKinds is every kind a manifest may write, sorted.
func SecretKinds() []string { return slices.Sorted(maps.Keys(secretKinds)) }

// KindName is the kind of s, naming the one an omitted kind stands for.
func (s Secret) KindName() string { return cmp.Or(s.Kind, KindPrintable) }

// Generated reports whether rhumb generates a value of this shape.
func (s Secret) Generated() bool { return secretKinds[s.KindName()].generated }

// Files is the files a value of this shape is made of, in the order they are
// written, or nil when it is one file.
func (s Secret) Files() []string { return slices.Clone(secretKinds[s.KindName()].files) }

// MadeFrom is the files of this shape that are made from file, such as the
// certificate from its key.
func (s Secret) MadeFrom(file string) []string {
	files := s.Files()
	i := slices.Index(files, file)
	if i < 0 {
		return nil
	}
	return files[i+1:]
}

// check says what is wrong with the shape a manifest wrote.
func (s Secret) check() error {
	kind, ok := secretKinds[s.KindName()]
	switch {
	case !ok:
		return fmt.Errorf("kind %q is not one of %s", s.Kind, strings.Join(SecretKinds(), ", "))
	case s.Bytes < 0:
		return fmt.Errorf("bytes %d is negative", s.Bytes)
	case kind.bytes == bytesRequired && s.Bytes == 0:
		return fmt.Errorf("kind %q needs bytes", s.KindName())
	case kind.bytes == bytesRefused && s.Bytes != 0:
		return fmt.Errorf("kind %q takes no bytes", s.KindName())
	}
	return nil
}

// checkOneFile is check for a place that holds one file: a service's secret
// block, whose value is a principal's, and one of a name's fields.
func (s Secret) checkOneFile() error {
	if files := s.Files(); len(files) > 0 {
		return fmt.Errorf("kind %q makes %s and is written on a name under self", s.KindName(), strings.Join(files, " and "))
	}
	return s.check()
}

// checkSecrets rejects a shape nothing can generate as written. Generating
// something else instead would leave a credential the program refuses, or one
// shorter or longer than its manifest says.
func checkSecrets(path string, m Manifest) error {
	if err := m.Secret.checkOneFile(); err != nil {
		return fmt.Errorf("parsing %s: secret: %w", path, err)
	}
	for _, name := range m.Self.Names() {
		decl := m.Self[name]
		if err := decl.Secret.check(); err != nil {
			return fmt.Errorf("parsing %s: self.%s: %w", path, name, err)
		}
		if len(decl.Fields) > 0 && len(decl.Files()) > 0 {
			return fmt.Errorf("parsing %s: self.%s: kind %q makes its own files and takes no fields", path, name, decl.KindName())
		}
		for _, field := range slices.Sorted(maps.Keys(decl.Fields)) {
			if err := decl.Fields[field].checkOneFile(); err != nil {
				return fmt.Errorf("parsing %s: self.%s.fields.%s: %w", path, name, field, err)
			}
		}
	}
	return nil
}
