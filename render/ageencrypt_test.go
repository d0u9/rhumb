package render

import (
	"io"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"

	"github.com/d0u9/rhumb/confgen"
)

func renderAgeEncrypt(template string) (string, error) {
	out, err := Render(Input{
		Target:       Target{Service: "s", Instance: "i"},
		Template:     template,
		DefaultsKind: confgen.DefaultsDocument,
		Self: map[string]any{
			"passphrase": "correct horse battery",
			"broken":     "correct\nhorse",
			"empty":      "",
			"token":      "invented-token",
		},
	})
	return string(out), err
}

// TestAgeEncrypt_OnlyThePassphraseOpensIt covers a file of credentials
// deployed where only a person holding the passphrase may read it.
func TestAgeEncrypt_OnlyThePassphraseOpensIt(t *testing.T) {
	out, err := renderAgeEncrypt(`{{ printf "TOKEN=%s\n" (secret "token") | ageEncrypt (secret "passphrase") }}`)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.HasPrefix(out, armor.Header+"\n") || !strings.HasSuffix(out, armor.Footer+"\n") {
		t.Fatalf("output is no armored age file:\n%s", out)
	}
	open := func(passphrase string) (string, error) {
		identity, err := age.NewScryptIdentity(passphrase)
		if err != nil {
			t.Fatal(err)
		}
		r, err := age.Decrypt(armor.NewReader(strings.NewReader(out)), identity)
		if err != nil {
			return "", err
		}
		plain, err := io.ReadAll(r)
		return string(plain), err
	}
	if got, err := open("correct horse battery"); err != nil || got != "TOKEN=invented-token\n" {
		t.Fatalf("decrypted %q, %v", got, err)
	}
	if _, err := open("wrong"); err == nil {
		t.Fatal("another passphrase opened the file")
	}
}

func TestAgeEncrypt_RefusesWhatCannotBeOpenedOrIsEmpty(t *testing.T) {
	for name, tc := range map[string]struct{ template, want string }{
		"empty passphrase":      {`{{ ageEncrypt (secret "empty") (secret "token") }}`, "the passphrase is empty"},
		"passphrase of 2 lines": {`{{ ageEncrypt (secret "broken") (secret "token") }}`, "line break"},
		"empty plaintext":       {`{{ ageEncrypt (secret "passphrase") (secret "empty") }}`, "nothing to encrypt"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := renderAgeEncrypt(tc.template)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to say %q", err, tc.want)
			}
			for _, secret := range []string{"invented-token", "horse"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("err = %v holds a secret", err)
				}
			}
		})
	}
}
