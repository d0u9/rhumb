// Package runmode owns how a program is kept running, however it runs: when it
// starts on its own, whether it is started again after it ends, and how long it
// has to stop. It says what is meant, never how a platform does it.
package runmode

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// When a program starts on its own.
const (
	StartBoot   = "boot"
	StartLogin  = "login"
	StartManual = "manual"
)

// Whether a program that ended is started again.
const (
	RestartAlways    = "always"
	RestartOnFailure = "on-failure"
	RestartNever     = "never"
)

// DefaultStopTimeout is long enough that no supported service manager or
// runtime gives a program less than it would without rhumb: a database cut
// short loses data, and one that stops sooner waits for nothing.
const DefaultStopTimeout = 90 * time.Second

// Mode is what a service's deploy.yaml, or an instance's deploy, writes. An
// empty field writes nothing.
type Mode struct {
	// Start is when it starts on its own. Empty is the automatic start of
	// whatever runs it.
	Start string `yaml:"start,omitempty"`
	// Restart is always when empty.
	Restart string `yaml:"restart,omitempty"`
	// StopTimeout is how long it has to end once asked to, before it is
	// killed: a duration such as 30s or 2m.
	StopTimeout string `yaml:"stop_timeout,omitempty"`
}

// field is one key of a written mode.
type field struct {
	key   string
	at    func(*Mode) *string
	check func(string) error
}

var fields = []field{
	{"start", func(m *Mode) *string { return &m.Start }, oneOf(StartBoot, StartLogin, StartManual)},
	{"restart", func(m *Mode) *string { return &m.Restart }, oneOf(RestartAlways, RestartOnFailure, RestartNever)},
	{"stop_timeout", func(m *Mode) *string { return &m.StopTimeout }, func(value string) error {
		_, err := parseTimeout(value)
		return err
	}},
}

func oneOf(values ...string) func(string) error {
	return func(value string) error {
		if slices.Contains(values, value) {
			return nil
		}
		return fmt.Errorf("%q is not %s or %s", value, strings.Join(values[:len(values)-1], ", "), values[len(values)-1])
	}
}

func parseTimeout(value string) (time.Duration, error) {
	d, err := time.ParseDuration(value)
	if err != nil || d < time.Second || d%time.Second != 0 {
		return 0, fmt.Errorf("%q is not a duration of whole seconds, such as 30s or 2m", value)
	}
	return d, nil
}

// Keys are the names of the fields as written.
func Keys() []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = f.key
	}
	return out
}

// Check returns why the mode is wrong, or nil.
func (m Mode) Check() error {
	for _, f := range fields {
		if value := *f.at(&m); value != "" {
			if err := f.check(value); err != nil {
				return fmt.Errorf("%s: %w", f.key, err)
			}
		}
	}
	return nil
}

// Of is the mode among the keys of a written mapping, checked. The other keys
// are not its own.
func Of(written map[string]any) (Mode, error) {
	var m Mode
	for _, f := range fields {
		value, set := written[f.key]
		if !set {
			continue
		}
		text, ok := value.(string)
		if !ok || text == "" {
			return Mode{}, fmt.Errorf("%s: %v is not a string that says one", f.key, value)
		}
		*f.at(&m) = text
	}
	return m, m.Check()
}

// Over is m laid over base, field by field.
func (m Mode) Over(base Mode) Mode {
	var out Mode
	for _, f := range fields {
		*f.at(&out) = cmp.Or(*f.at(&m), *f.at(&base))
	}
	return out
}

// Manual says that nothing but a person or another program starts it.
func (m Mode) Manual() bool { return m.Start == StartManual }

// RestartOr is Restart, or what an unwritten one means.
func (m Mode) RestartOr() string { return cmp.Or(m.Restart, RestartAlways) }

// StopSeconds is the time to stop, or DefaultStopTimeout when none is written.
// A mode that Check refuses has no meaning here.
func (m Mode) StopSeconds() int {
	d, err := parseTimeout(m.StopTimeout)
	if err != nil {
		d = DefaultStopTimeout
	}
	return int(d / time.Second)
}

// ErrSchedule is a restart written for a program that runs on a schedule.
var ErrSchedule = errors.New("restart is for a program that keeps running; one with a schedule runs again at its next time")

// CheckScheduled returns why a program that runs on a schedule cannot have the
// mode, or nil.
func (m Mode) CheckScheduled() error {
	if m.Restart != "" {
		return ErrSchedule
	}
	return nil
}
