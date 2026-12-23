package deploy

import (
	"errors"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/limits"
)

// Docker's own bounds: less memory, or a smaller share of a CPU, is an error
// when it creates the container.
const (
	dockerMinMemory   = 6 << 20
	dockerMinMilliCPU = 10
)

// checkContainerLimits returns why a container cannot be held to m's
// limits, or nil.
func checkContainerLimits(m bundle.Manifest) error {
	l := m.Limits
	if len(l.Finite()) == 0 {
		return nil
	}
	if m.Container != nil && m.Container.Compose != "" {
		return errors.New("limits: the service writes its own compose file, which has to set them itself")
	}
	if l.Swap.Finite() && !l.Memory.Finite() {
		return errors.New("limits.swap: a container's swap is limited only together with its memory; write limits.memory too")
	}
	if l.Memory.Finite() && l.Memory.Max < dockerMinMemory {
		return errors.New("limits.memory: a container takes at least 6m")
	}
	if l.CPUs.Finite() && l.CPUs.Max < dockerMinMilliCPU {
		return errors.New("limits.cpus: a container takes at least 0.01")
	}
	if l.Swap.Finite() && l.Memory.Max+l.Swap.Max < 0 {
		return errors.New("limits: memory and swap together are out of range")
	}
	return checkCgroupLimits(l)
}

// composeLimits is l as keys of a compose service. Compose counts swap
// together with memory, and one memory limit alone would limit swap too, so
// swap is always written beside it. Docker's own word for no process limit
// leaves the one a service manager gives every container, so unlimited is
// written as the most there can be.
func composeLimits(l *limits.Limits) map[string]any {
	keys := map[string]any{}
	if l == nil {
		return keys
	}
	if l.Memory.Finite() {
		keys["mem_limit"] = l.Memory.Max
		keys["memswap_limit"] = -1
		if l.Swap.Finite() {
			keys["memswap_limit"] = l.Memory.Max + l.Swap.Max
		}
	}
	if l.CPUs.Finite() {
		keys["cpus"] = float64(l.CPUs.Max) / limits.MilliCPU
	}
	if l.PIDs != nil {
		keys["pids_limit"] = maxLinuxPIDs
		if l.PIDs.Finite() {
			keys["pids_limit"] = l.PIDs.Max
		}
	}
	return keys
}

// dockerLimit is one limit ctl asks the machine about: Docker drops one its
// kernel cannot enforce with only a warning.
type dockerLimit struct {
	Key string
	// Field is what `docker info` calls the support.
	Field string
}

func dockerLimits(l *limits.Limits) []dockerLimit {
	fields := map[string]string{"memory": "MemoryLimit", "swap": "SwapLimit", "cpus": "CPUCfsQuota", "pids": "PidsLimit"}
	var out []dockerLimit
	for _, key := range l.Finite() {
		out = append(out, dockerLimit{Key: key, Field: fields[key]})
	}
	return out
}

// dockerMilliCPUs is what the machine must have for its CPU limit, which
// Docker refuses above the CPUs there are; 0 without one.
func dockerMilliCPUs(l *limits.Limits) int64 {
	if l == nil || !l.CPUs.Finite() {
		return 0
	}
	return l.CPUs.Max
}

// dockerLimitShell is ctl's check that the machine enforces the limits,
// made before anything changes.
const dockerLimitShell = `{{define "limits_preflight"}}{{if .Limits}}
# Docker drops a limit its kernel cannot enforce, with only a warning, so ask
# before anything changes.
require_limit() {
	supported=$(docker info --format "{{"{{.$2}}"}}") || supported=
	[ "$supported" = true ] || {
		echo "limits.$1: this machine's container runtime cannot enforce it, or does not say so (docker info $2: ${supported:-no answer}). Nothing was changed." >&2
		exit 1
	}
}
limits_preflight() {
{{- range .Limits}}
	require_limit {{.Key}} {{.Field}}
{{- end}}
{{- with .MilliCPUs}}
	cpus=$(docker info --format '{{"{{.NCPU}}"}}') || cpus=
	case "$cpus" in
	""|*[!0-9]*)
		echo "limits.cpus: this machine's container runtime does not say how many CPUs it has. Nothing was changed." >&2
		exit 1
		;;
	esac
	[ "$((cpus * {{$.MilliCPU}}))" -ge {{.}} ] || {
		echo "limits.cpus: this machine's container runtime has fewer CPUs: $cpus. Nothing was changed." >&2
		exit 1
	}
{{- end}}
}
{{end}}{{end}}`
