package envfile

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestEnvfileHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/envfile" {
			t.Errorf("envfile imports %s", dep)
		}
	}
}

func TestParseAndEncode(t *testing.T) {
	const file = "# comment\n\nPLAIN=a b # c\nEMPTY=\nQUOTED=' it's $HOME '\nSPECIAL=$a\\\"`x`\\\nURL=https://example.com/?a=1&b=2\nTAIL='x\\'"
	vars, err := Parse([]byte(file))
	want := []Var{{"PLAIN", "a b # c"}, {"EMPTY", ""}, {"QUOTED", " it's $HOME "}, {"SPECIAL", "$a\\\"`x`\\"}, {"URL", "https://example.com/?a=1&b=2"}, {"TAIL", `x\`}}
	if err != nil || !slices.Equal(vars, want) {
		t.Fatalf("got %q, %v", vars, err)
	}
	const encoded = "PLAIN=\"a b # c\"\nEMPTY=\"\"\nQUOTED=\" it's \\$HOME \"\nSPECIAL=\"\\$a\\\\\\\"`x`\\\\\"\nURL=\"https://example.com/?a=1&b=2\"\nTAIL=\"x\\\\\"\n"
	if got := string(Encode(vars)); got != encoded {
		t.Errorf("encoded\n%s\nwant\n%s", got, encoded)
	}
}

func TestParseRefuses(t *testing.T) {
	for line, want := range map[string]string{
		"secret":              "is not NAME=VALUE",
		"export A=secret":     "is not NAME=VALUE",
		" A=secret":           "is not NAME=VALUE",
		"secret= x":           "begins or ends with a space",
		"A.B=secret":          "is not NAME=VALUE",
		"A= secret":           "begins or ends with a space",
		"A=secret\r":          "control character",
		"A=secret ":           "begins or ends with a space",
		"A=\"secret\"":        "begins with a double quote",
		"A='secret":           "does not end with one",
		"A='":                 "does not end with one",
		"A=secret\x00":        "control character",
		"A=secret\xff":        "control character",
		"A='secret' # secret": "does not end with one",
	} {
		_, err := Parse([]byte("B=1\n" + line + "\n"))
		if err == nil || !strings.HasPrefix(err.Error(), "line 2: ") || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: got %v, want %q", line, err, want)
		}
	}
}
