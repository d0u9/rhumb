package secretstore

import (
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"testing"
	"uuid"

	"github.com/d0u9/rhumb/confgen"
)

func TestEveryGeneratedKindHasAGenerator(t *testing.T) {
	for _, kind := range confgen.SecretKinds() {
		_, ok := generators[kind]
		if want := (confgen.Secret{Kind: kind}).Generated(); ok != want {
			t.Errorf("kind %q has a generator: %t, want %t", kind, ok, want)
		}
	}
	for kind := range generators {
		if !(confgen.Secret{Kind: kind}).Generated() {
			t.Errorf("a generator exists for %q, which confgen does not generate", kind)
		}
	}
}

func generateOne(shape confgen.Secret) (string, error) {
	generate, ok := generators[shape.KindName()]
	if !ok {
		return "", errors.New("no generator")
	}
	values, err := generate(generation{Request: Request{Shape: shape}})
	return values[""], err
}

func TestGenerate_Shapes(t *testing.T) {
	printable := func(length string) func(string) bool {
		return regexp.MustCompile(`^[A-Za-z0-9]{` + length + `}$`).MatchString
	}
	for _, tc := range []struct {
		name  string
		shape confgen.Secret
		valid func(string) bool
	}{
		{"omitted", confgen.Secret{}, printable("32")},
		{"omitted kind with bytes", confgen.Secret{Bytes: 12}, printable("12")},
		{"printable", confgen.Secret{Kind: confgen.KindPrintable}, printable("32")},
		{"printable with bytes", confgen.Secret{Kind: confgen.KindPrintable, Bytes: 24}, printable("24")},
		{"base64", confgen.Secret{Kind: confgen.KindBase64, Bytes: 16}, func(v string) bool {
			raw, err := base64.StdEncoding.DecodeString(v)
			return err == nil && len(raw) == 16
		}},
		{"uuid", confgen.Secret{Kind: confgen.KindUUID}, func(v string) bool {
			id, err := uuid.Parse(v)
			return err == nil && id.String() == v && v[14] == '4'
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, err := generateOne(tc.shape)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.valid(first) {
				t.Errorf("value %q does not have the shape %+v", first, tc.shape)
			}
			if second, err := generateOne(tc.shape); err != nil || second == first {
				t.Errorf("a second value = %q, %v; want a different one", second, err)
			}
		})
	}
}

func TestGenerate_RefusesAKindNothingGenerates(t *testing.T) {
	root := t.TempDir()
	p := Path{Instance: "node-1/app", Port: SelfPort, Name: "token"}
	err := Generate(root, []Path{p}, func(Path) (Request, bool) {
		return Request{Shape: confgen.Secret{Kind: "example"}}, true
	})
	if err == nil || !strings.Contains(err.Error(), `nothing generates a secret of kind "example"`) {
		t.Errorf("Generate = %v, want the kind refused", err)
	}
}
