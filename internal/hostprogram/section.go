package hostprogram

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/internal/platform"
)

// Section is the host section of deploy.yaml as written: a program, and what is
// different about it on some platforms.
type Section struct {
	Program `yaml:",inline"`
	// Platforms hold, by GOOS or GOOS/GOARCH, the fields that replace the program's
	// own there, each as a whole. The narrower name goes over the wider.
	Platforms map[string]Program `yaml:"platforms"`
}

// For is the program on a machine of target, a GOOS/GOARCH, which may be empty only
// when no platform differs.
func (s Section) For(target string) (Program, error) {
	if len(s.Platforms) == 0 {
		return s.Program, nil
	}
	if target == "" {
		return s.Program, errors.New("it is written differently for some platforms, and the node writes no platform")
	}
	out := s.Program
	for _, name := range []string{platform.OS(target), target} {
		lay(&out, s.Platforms[name])
	}
	return out, nil
}

// lay replaces the fields of p that over writes. One written empty, as [] or {},
// is written.
func lay(p *Program, over Program) {
	to, from := reflect.ValueOf(p).Elem(), reflect.ValueOf(over)
	for i := range from.NumField() {
		if !from.Field(i).IsZero() {
			to.Field(i).Set(from.Field(i))
		}
	}
	// It has no list to be empty: {} is what takes it away.
	if c := over.SelfSigned; c != nil && *c == (SelfSigned{}) {
		p.SelfSigned = nil
	}
}

// Variant is the program a section is on one platform, a GOOS or GOOS/GOARCH. The one
// without a name is of every platform the section does not name.
type Variant struct {
	Platform string
	Program
}

// check is what try says of v, with the platform it is written for.
func (v Variant) check(try func(Program) error) error {
	err := try(v.Program)
	if err == nil || v.Platform == "" {
		return err
	}
	return fmt.Errorf("platforms.%s: %w", v.Platform, err)
}

// Programs is every program s can be, the one without a name first.
func (s Section) Programs() []Variant {
	out := []Variant{{Program: s.Program}}
	for _, name := range slices.Sorted(maps.Keys(s.Platforms)) {
		// A system alone has no architecture to lay a narrower one over.
		p := s.Program
		if system := platform.OS(name); system != name {
			lay(&p, s.Platforms[system])
		}
		lay(&p, s.Platforms[name])
		out = append(out, Variant{name, p})
	}
	return out
}

// CheckWritten is Program.CheckWritten of each program s can be.
func (s Section) CheckWritten() error {
	for _, v := range s.Programs() {
		if err := v.check(Program.CheckWritten); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Platforms)) {
		// A GOOS alone is checked with any architecture.
		full := name
		if !strings.Contains(name, "/") {
			full += "/amd64"
		}
		if err := platform.Check(full); err != nil {
			return fmt.Errorf("platforms.%s: not a system, such as linux, or a system with an architecture, such as linux/arm64", name)
		}
	}
	return nil
}

// CheckScheduled is Program.CheckScheduled of each program s can be.
func (s Section) CheckScheduled() error {
	for _, v := range s.Programs() {
		if err := v.check(Program.CheckScheduled); err != nil {
			return err
		}
	}
	return nil
}
