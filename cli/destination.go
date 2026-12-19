package cli

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/d0u9/rhumb/deploy"
)

// interruptible turns an interrupt into an error while a command publishes, so
// deferred cleanup removes plaintext staging. A prompt stays outside it.
func interruptible() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// Destination publishes files or a set of independently managed directories.
type Destination interface {
	FileTarget
	Close()
	Plan(dirs []string, marker, ownership string) (Plan, error)
}

func (LocalTarget) Close() {}

// Build returns the owned paths for each requested directory.
type Build func(root string) (map[string][]string, error)

type Plan struct {
	// Existing lists the directories that already hold a bundle.
	Existing []string
	Publish  func(context.Context, Build) error
	// Staged says Publish builds privately first, so nothing is written to
	// the destination until Publish succeeds.
	Staged bool
}

func (d LocalTarget) Plan(dirs []string, marker, _ string) (Plan, error) {
	var plan Plan
	for _, dir := range dirs {
		exists, err := d.Exists(filepath.Join(dir, marker))
		if err != nil {
			return Plan{}, err
		}
		if exists {
			plan.Existing = append(plan.Existing, dir)
		}
	}
	plan.Publish = func(_ context.Context, build Build) error {
		_, err := build(string(d))
		return err
	}
	return plan, nil
}

// Target keeps configured defaults local. Only explicit destinations opt into
// the calling application's transport registry.
func (s Settings) Target(where string, explicit bool) (Destination, error) {
	if explicit && s.Destination != nil {
		return s.Destination(where)
	}
	return LocalTarget(where), nil
}

// PublishBundles lets the same builder check identity and declare ownership
// for both standalone and multi-instance builds.
func (d Plan) PublishBundles(ctx context.Context, where string, dirs []string, build func(string) ([]deploy.BuildResult, error)) ([]deploy.BuildResult, error) {
	var results []deploy.BuildResult
	err := d.Publish(ctx, func(root string) (map[string][]string, error) {
		built, err := build(root)
		managed := make(map[string][]string, len(built))
		for i, result := range built {
			managed[dirs[i]] = result.Managed
			result.Destination = filepath.Join(where, dirs[i])
			results = append(results, result)
		}
		return managed, err
	})
	if err != nil && d.Staged {
		return nil, err
	}
	return results, err
}
