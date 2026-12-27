package render

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/d0u9/rhumb/confgen"
)

func renderBcrypt(password string) (string, error) {
	out, err := Render(Input{
		Target:       Target{Service: "s", Instance: "i"},
		Template:     `{{ range principals "web" }}{{ bcrypt .Secret }}{{ end }}`,
		DefaultsKind: confgen.DefaultsDocument,
		Principals:   map[string][]Principal{"web": {{Name: "alice", Secret: password}}},
	})
	return string(out), err
}

// TestBcrypt_OnlyThePasswordMatches covers an account file that lets a program
// check a principal's password without holding it.
func TestBcrypt_OnlyThePasswordMatches(t *testing.T) {
	for name, password := range map[string]string{
		"ordinary":     "invented-password",
		"longest read": strings.Repeat("x", 72),
	} {
		t.Run(name, func(t *testing.T) {
			hash, err := renderBcrypt(password)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
				t.Fatalf("the password does not match %q: %v", hash, err)
			}
			if bcrypt.CompareHashAndPassword([]byte(hash), []byte("wrong")) == nil {
				t.Fatal("another password matches")
			}
		})
	}
}

func TestBcrypt_RefusesWhatItCannotHash(t *testing.T) {
	long := strings.Repeat("x", 73)
	for name, tc := range map[string]struct{ password, want string }{
		"empty":    {"", "the password is empty"},
		"too long": {long, "72 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := renderBcrypt(tc.password)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to say %q", err, tc.want)
			}
			if strings.Contains(err.Error(), long) {
				t.Fatalf("err = %v holds the password", err)
			}
		})
	}
}
