// Package limits owns the resource limits of a running program, shared by
// the inventory, a service's manifest and the bundle manifest. It says what
// is limited, never how a platform enforces it.
package limits

import (
	"cmp"
	"errors"
	"fmt"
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

// Limits is what one program, with every process it starts, may use at most.
// A nil field declares nothing about that resource.
type Limits struct {
	// Memory and Swap are bytes. Swap is swap space alone, without Memory.
	Memory *Limit
	Swap   *Limit
	// CPUs is thousandths of a CPU.
	CPUs *Limit
	// PIDs counts processes and threads.
	PIDs *Limit
}

// Limit is one declared limit. Max means nothing when Unlimited.
type Limit struct {
	Max       int64
	Unlimited bool
}

// Finite reports whether l sets a limit something has to enforce.
func (l *Limit) Finite() bool { return l != nil && !l.Unlimited }

// field is one key of the written block.
type field struct {
	key    string
	at     func(*Limits) **Limit
	parse  func(string) (int64, error)
	format func(int64) string
}

var fields = []field{
	{"memory", func(l *Limits) **Limit { return &l.Memory }, parsePositiveSize, formatSize},
	{"swap", func(l *Limits) **Limit { return &l.Swap }, parseSize, formatSize},
	{"cpus", func(l *Limits) **Limit { return &l.CPUs }, parseCPUs, formatCPUs},
	{"pids", func(l *Limits) **Limit { return &l.PIDs }, parseCount, formatCount},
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
		var unknown []string
		for key := range written {
			unknown = append(unknown, key)
		}
		slices.Sort(unknown)
		return fmt.Errorf("line %d: limits: unknown %s", node.Line, strings.Join(unknown, ", "))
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
	if value.Value == Unlimited {
		return &Limit{Unlimited: true}, nil
	}
	limit, err := f.parse(value.Value)
	if err != nil {
		return nil, fmt.Errorf("%q is not %w, or %s", value.Value, err, Unlimited)
	}
	return &Limit{Max: limit}, nil
}

// MarshalYAML writes the block back as a user would.
func (l Limits) MarshalYAML() (any, error) {
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, f := range fields {
		limit := *f.at(&l)
		if limit == nil {
			continue
		}
		text := Unlimited
		if limit.Finite() {
			text = f.format(limit.Max)
		}
		out.Content = append(out.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: f.key}, &yaml.Node{Kind: yaml.ScalarNode, Value: text})
	}
	return out, nil
}

// Each form's error completes "is not ...".
var (
	errSize             = errors.New("a whole number of k, m, g or t, such as 512m")
	errSizeOrZero       = errors.New("0 or a whole number of k, m, g or t, such as 512m")
	errCPUs             = errors.New("a number of CPUs above 0 with at most three decimals, such as 1.5")
	errCount            = errors.New("a whole number above 0")
	sizeForm            = regexp.MustCompile(`^([0-9]+)([kmgt])$`)
	cpusForm            = regexp.MustCompile(`^([0-9]+)(?:\.([0-9]{1,3}))?$`)
	countForm           = regexp.MustCompile(`^[0-9]+$`)
	units               = "kmgt"
	bytesPerK     int64 = 1024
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

func formatSize(n int64) string {
	unit := ""
	for _, u := range units {
		if n == 0 || n%bytesPerK != 0 {
			break
		}
		n /= bytesPerK
		unit = string(u)
	}
	return strconv.FormatInt(n, 10) + unit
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

func formatCPUs(n int64) string {
	whole := strconv.FormatInt(n/MilliCPU, 10)
	rest := strings.TrimRight(fmt.Sprintf("%03d", n%MilliCPU), "0")
	if rest == "" {
		return whole
	}
	return whole + "." + rest
}

func parseCount(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n == 0 || !countForm.MatchString(s) {
		return 0, errCount
	}
	return n, nil
}

func formatCount(n int64) string { return strconv.FormatInt(n, 10) }
