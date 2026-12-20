package cli

import (
	"errors"

	"io"

	"strings"
)

func artifactExport(in io.Reader, out io.Writer, _ io.Writer, args []string, flags Flags, s Settings) error {
	if len(args) != 2 || !strings.HasPrefix(args[0], "node:") {
		return errors.New("expected node:<id> <artifact>")
	}
	dir, archive := flags.Path("to"), flags.Path("zip")
	if (dir == "") == (archive == "") || dir == "-" || archive == "-" {
		return errors.New("specify one destination with --to or --zip")
	}
	loaded, err := LoadValid(Settings{Root: s.Root})
	if err != nil {
		return err
	}
	files, err := loaded.ArtifactFiles(s.Root, s.Secrets, strings.TrimPrefix(args[0], "node:"), args[1], archive != "")
	if err != nil {
		return err
	}
	warning := ""
	n, _ := loaded.Inv.NodeByID(strings.TrimPrefix(args[0], "node:"))
	if len(n.Artifacts[args[1]].Exports) > 0 {
		warning = "This artifact contains plaintext credentials."
	}
	return confirmExport(in, out, files, dir, archive, flags, s, warning)
}
