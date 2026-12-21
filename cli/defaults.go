package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/d0u9/rhumb/engine"
)

func defaultsCommand(_ io.Reader, out io.Writer, _ io.Writer, args []string, _ Flags, s Settings) error {
	if len(args) != 1 || s.Root == "" {
		return fmt.Errorf("usage: rhumb --root <dir> defaults <service>")
	}
	defaults, err := engine.ServiceDefaults(s.Root, args[0])
	if err != nil {
		return err
	}
	data, err := json.Marshal(defaults)
	if err != nil {
		return fmt.Errorf("service %q: encoding defaults.yaml: %w", args[0], err)
	}
	_, err = out.Write(append(data, '\n'))
	return err
}
