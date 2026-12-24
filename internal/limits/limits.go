// Package limits owns the resource limits of a running program, shared by
// the inventory, a service's manifest and the bundle manifest. It says what
// is limited, never how a platform enforces it.
package limits

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Unlimited is the written value that says a resource has no limit, over a
// service's default and the machine's own policy.
const Unlimited = "unlimited"

// MilliCPU is one CPU in the unit Limits.CPUs counts.
const MilliCPU = 1000

// Limits is what one program, with every process it starts, may use at most, but
// for OpenFiles.
// A nil field declares nothing about that resource.
type Limits struct {
	// Memory and Swap are bytes. Swap is swap space alone, without Memory.
	Memory *Limit `yaml:"memory,omitempty"`
	Swap   *Limit `yaml:"swap,omitempty"`
	// CPUs is thousandths of a CPU.
	CPUs *Limit `yaml:"cpus,omitempty"`
	// PIDs counts processes and threads.
	PIDs *Limit `yaml:"pids,omitempty"`
	// OpenFiles is of each process alone: no platform counts a program's
	// together. A system always has a highest number, so it is never Unlimited.
	OpenFiles *Limit `yaml:"open_files,omitempty"`
}

// Limit is one declared limit, as Written. Max means nothing when that is
// Unlimited.
type Limit struct {
	Max     int64
	Written string
}

// Finite reports whether l sets a limit something has to enforce.
func (l *Limit) Finite() bool { return l != nil && l.Written != Unlimited }

// MarshalYAML writes the limit back as the user did.
func (l Limit) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: l.Written}, nil
}

// field is one key of the written block.
type field struct {
	key   string
	at    func(*Limits) **Limit
	parse func(string) (int64, error)
	// capped is set when every machine limits it, whatever is written.
	capped bool
}

var fields = []field{
	{key: "memory", at: func(l *Limits) **Limit { return &l.Memory }, parse: parsePositiveSize},
	{key: "swap", at: func(l *Limits) **Limit { return &l.Swap }, parse: parseSize},
	{key: "cpus", at: func(l *Limits) **Limit { return &l.CPUs }, parse: parseCPUs},
	{key: "pids", at: func(l *Limits) **Limit { return &l.PIDs }, parse: parseCount},
	{key: "open_files", at: func(l *Limits) **Limit { return &l.OpenFiles }, parse: parseCount, capped: true},
}

// Finite is the keys of the limits something has to enforce, in a fixed order.
func (l *Limits) Finite() []string {
	if l == nil {
		return nil
	}
	var keys []string
	for _, f := range fields {
		if (*f.at(l)).Finite() {
			keys = append(keys, f.key)
		}
	}
	return keys
}

// Over is l laid over base key by key, sharing nothing with either. It is
// nil when neither declares a limit.
func (l *Limits) Over(base *Limits) *Limits {
	l, base = cmp.Or(l, &Limits{}), cmp.Or(base, &Limits{})
	var out Limits
	declared := false
	for _, f := range fields {
		if value := cmp.Or(*f.at(l), *f.at(base)); value != nil {
			copied := *value
			*f.at(&out) = &copied
			declared = true
		}
	}
	if !declared {
		return nil
	}
	return &out
}

func (l *Limits) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: limits must be a mapping", node.Line)
	}
	var written map[string]yaml.Node
	if err := node.Decode(&written); err != nil {
		return err
	}
	var out Limits
	for _, f := range fields {
		value, set := written[f.key]
		if !set {
			continue
		}
		delete(written, f.key)
		limit, err := parseLimit(f, value)
		if err != nil {
			return fmt.Errorf("line %d: limits.%s: %w", value.Line, f.key, err)
		}
		*f.at(&out) = limit
	}
	if len(written) > 0 {
		return fmt.Errorf("line %d: limits: unknown %s", node.Line, strings.Join(slices.Sorted(maps.Keys(written)), ", "))
	}
	*l = out
	return nil
}

func parseLimit(f field, value yaml.Node) (*Limit, error) {
	if value.Kind == yaml.AliasNode {
		value = *value.Alias
	}
	if value.Kind != yaml.ScalarNode || value.ShortTag() == "!!null" {
		return nil, errors.New("must be a value")
	}
	if value.Value == Unlimited && f.capped {
		return nil, fmt.Errorf("every system has a highest number of its own, so there is no %s; write a number", Unlimited)
	}
	if value.Value == Unlimited {
		return &Limit{Written: Unlimited}, nil
	}
	limit, err := f.parse(value.Value)
	if err != nil && f.capped {
		return nil, fmt.Errorf("%q is not %w", value.Value, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%q is not %w, or %s", value.Value, err, Unlimited)
	}
	return &Limit{Max: limit, Written: value.Value}, nil
}

// Each form's error completes "is not ...".
var (
	errSize       = errors.New("a whole number of k, m, g or t, such as 512m")
	errSizeOrZero = errors.New("0 or a whole number of k, m, g or t, such as 512m")
	errCPUs       = errors.New("a number of CPUs above 0 with at most three decimals, such as 1.5")
	errCount      = errors.New("a whole number above 0")
	sizeForm      = regexp.MustCompile(`^([0-9]+)([kmgt])$`)
	cpusForm      = regexp.MustCompile(`^([0-9]+)(?:\.([0-9]{1,3}))?$`)
)

// units are the size suffixes, each bytesPerK times the one before.
const (
	units           = "kmgt"
	bytesPerK int64 = 1024
)

func parsePositiveSize(s string) (int64, error) {
	n, err := parseSize(s)
	if err != nil || n == 0 {
		return 0, errSize
	}
	return n, nil
}

// parseSize reads a size in units of 1024. A bare number is refused, since
// it does not say its unit.
func parseSize(s string) (int64, error) {
	if s == "0" {
		return 0, nil
	}
	parts := sizeForm.FindStringSubmatch(s)
	if parts == nil {
		return 0, errSizeOrZero
	}
	n, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, errSizeOrZero
	}
	for range strings.Index(units, parts[2]) + 1 {
		if n > math.MaxInt64/bytesPerK {
			return 0, errSizeOrZero
		}
		n *= bytesPerK
	}
	return n, nil
}

func parseCPUs(s string) (int64, error) {
	parts := cpusForm.FindStringSubmatch(s)
	if parts == nil {
		return 0, errCPUs
	}
	n, err := strconv.ParseInt(parts[1]+(parts[2] + "000")[:3], 10, 64)
	if err != nil || n == 0 {
		return 0, errCPUs
	}
	return n, nil
}

func parseCount(s string) (int64, error) {
	n, err := strconv.ParseUint(s, 10, 63)
	if err != nil || n == 0 {
		return 0, errCount
	}
	return int64(n), nil
}
