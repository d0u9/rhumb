package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// A file or a pipe is not a person: it fails at once, even one that stays
// open or holds an answer.
func TestConfirmWithoutTerminalFailsAtOnce(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	var out bytes.Buffer
	if got, err := Confirm(r, &out, "Proceed? [y/N] ", "--overwrite --yes"); got || err == nil || !strings.Contains(err.Error(), "--overwrite --yes") || out.Len() != 0 {
		t.Fatalf("open pipe: got %t, %v, output %q", got, err, out.String())
	}
	if got, err := Confirm(strings.NewReader(""), &out, "Proceed? [y/N] ", "--overwrite --yes"); got || err == nil {
		t.Fatalf("ended input: got %t, %v", got, err)
	}
}
