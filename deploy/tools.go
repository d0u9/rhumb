package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/relpath"
)

// A private tool must be ready to execute before the bundle leaves the builder.
type toolSource interface {
	binarySource
	pinned(hostprogram.Binary) bool
	tool(hostprogram.Binary, string, Options, string, *releaseResolver) (string, error)
}

type plannedTool struct {
	binary hostprogram.Binary
	source toolSource
}

type toolPlan []plannedTool

func planTools(svc hostprogram.Service, platform string, opt Options) (toolPlan, error) {
	var plan toolPlan
	names := []string{svc.Binary.Name, svc.Binary.Name + ".gz"}
	for _, b := range svc.Tools {
		if err := b.Check(); err != nil {
			return nil, fmt.Errorf("tool %q: %w", b.Name, err)
		}
		source, ok := binarySources[b.Names()[0]].(toolSource)
		if !ok {
			return nil, fmt.Errorf("tool %q needs a local build or release", b.Name)
		}
		if !source.pinned(b) {
			return nil, fmt.Errorf("tool %q needs an explicit version", b.Name)
		}
		if strings.ContainsAny(b.Name, ":") {
			return nil, fmt.Errorf("invalid tool name %q", b.Name)
		}
		if err := source.check(hostprogram.Service{Program: hostprogram.Program{Binary: b}}, platform, opt); err != nil {
			return nil, fmt.Errorf("tool %q: %w", b.Name, err)
		}
		names = append(names, b.Name)
		plan = append(plan, plannedTool{b, source})
	}
	return plan, relpath.CheckFilePaths(slices.Values(names), relpath.CheckPath)
}

func (plan toolPlan) stage(dst, work, platform string, opt Options, releases *releaseResolver) error {
	for _, t := range plan {
		name := t.binary.Name
		target := filepath.Join(dst, bundle.RuntimeDir, "bin", name)
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			return fmt.Errorf("tool %q conflicts with a bundled file", name)
		}
		dir, err := os.MkdirTemp(work, "tool-")
		if err != nil {
			return err
		}
		from, err := t.source.tool(t.binary, platform, opt, dir, releases)
		if err != nil {
			return fmt.Errorf("tool %q: %w", name, err)
		}
		if err := copyFile(from, target, 0755); err != nil {
			return err
		}
	}
	return nil
}
