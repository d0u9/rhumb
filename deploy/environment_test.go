package deploy

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/envfile"
)

// ctl run gives the program the values the file was written with, whatever the
// shell would make of them, and runs nothing in it.
func TestLoadEnv_ReadsBackWhatIsEncoded(t *testing.T) {
	const text = `A=1
SPACED=' a  b '
SPECIAL=$HOME \ "x" 'y' ` + "`touch ran`" + ` $(touch ran) # not a comment
TAIL=a\
QUOTE=a"
EMPTY=
UNICODE=héllo
`
	vars, err := envfile.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "app.env")
	writeGoldenInput(t, file, envfile.Encode(vars), 0o600)
	_, body, _ := strings.Cut(hostShell, "\nload_env() {")
	body, _, _ = strings.Cut(body, "\n}")
	script := "set -eu\nload_env() {" + body + "\n}\nload_env " + shQuote(file) + "\n"
	for _, v := range vars {
		script += "printf '%s=%s\\n' " + v.Name + " \"$" + v.Name + "\"\n"
	}
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	want := strings.Replace(text, "' a  b '", " a  b ", 1)
	if err != nil || string(out) != want {
		t.Errorf("%v\n%s\nwant\n%s", err, out, want)
	}
	if exists(filepath.Join(dir, "ran")) {
		t.Error("the file was run")
	}
}
