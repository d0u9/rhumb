package cli

import (
	"errors"

	"github.com/d0u9/rhumb/deploy"
	"github.com/d0u9/rhumb/engine"
)

// Settings is where a command finds a generator root and writes: the
// generator root, the directory its secrets are stored in, the default
// export destination, and the deploy options a bundle starts from before
// its flags. A caller fills it from flags or its own configuration.
type Settings struct {
	Root      string
	Secrets   string
	ExportDir string
	Deploy    deploy.Options
	// Destination resolves explicit export targets. Nil uses local files.
	Destination func(string) (Destination, error)
}

// Load loads the generator root s names.
func Load(s Settings) (engine.Loaded, error) {
	if s.Root == "" {
		return engine.Loaded{}, errors.New("no generator root given")
	}
	return engine.Load(s.Root)
}

// LoadValid loads the generator root s names and refuses one that does not
// check clean, as every command that writes or prints from the resolved inventory must.
func LoadValid(s Settings) (engine.Loaded, error) {
	l, err := Load(s)
	if err != nil {
		return l, err
	}
	return l, engine.RefuseInvalid(l)
}
