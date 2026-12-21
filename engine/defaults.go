package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/render"
)

// ServiceDefaults reads only the named service's defaults as seen by defaults().
func ServiceDefaults(root, service string) (map[string]any, error) {
	file := filepath.Join(confgen.ServicesDir, service, confgen.DefaultsFilename)
	dir, found, err := confgen.ServiceDirectory(root, service)
	if err != nil {
		return nil, fmt.Errorf("service %q: %s: %w", service, file, err)
	}
	if !found {
		return nil, fmt.Errorf("unknown service %q: %s", service, file)
	}
	data, err := readDefaults(filepath.Join(root, dir), true)
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		return nil, fmt.Errorf("service %q: %s: %w", service, file, err)
	}
	defaults, err := render.DecodeDefaults(data)
	if err != nil {
		return nil, fmt.Errorf("service %q: %s: %w", service, file, err)
	}
	return defaults, nil
}
