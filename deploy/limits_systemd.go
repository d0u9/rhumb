package deploy

import (
	"errors"
	"fmt"

	"github.com/d0u9/rhumb/internal/limits"
)

// cgroupFS is where a machine with the unified hierarchy shows its
// controllers.
const cgroupFS = "/sys/fs/cgroup"

// milliCPUPercent is one percent of a CPU, the unit CPUQuota= takes.
const milliCPUPercent = limits.MilliCPU / 100

// systemdLimit is one limit as the unit writes it, and what the machine
// needs to enforce it.
type systemdLimit struct {
	Key string
	// Line is the unit's setting.
	Line string
	// Controller and Property are the cgroup controller that enforces the
	// setting and the manager's name of it, asked for when Finite. The kernel
	// itself keeps one without a controller.
	Controller, Property string
	Finite               bool
}

// checkSystemdLimits returns why a unit cannot hold a program to l, or nil.
func checkSystemdLimits(l *limits.Limits) error {
	if l != nil && l.CPUs.Finite() && l.CPUs.Max%milliCPUPercent != 0 {
		return errors.New("limits.cpus: systemd takes whole percents of a CPU; write at most two decimals")
	}
	return checkCgroupLimits(l)
}

func systemdLimits(l *limits.Limits) []systemdLimit {
	if l == nil {
		return nil
	}
	var out []systemdLimit
	add := func(key string, limit *limits.Limit, setting, controller, property, unit string, scale int64) {
		if limit == nil {
			return
		}
		value := "infinity"
		if limit.Finite() {
			value = fmt.Sprintf("%d%s", limit.Max/scale, unit)
		}
		out = append(out, systemdLimit{Key: key, Line: setting + "=" + value, Controller: controller, Property: property, Finite: limit.Finite()})
	}
	add("memory", l.Memory, "MemoryMax", "memory", "MemoryMax", "", 1)
	add("swap", l.Swap, "MemorySwapMax", "memory", "MemorySwapMax", "", 1)
	// CPUQuota has no word for unlimited: a unit without it has no quota.
	if l.CPUs.Finite() {
		add("cpus", l.CPUs, "CPUQuota", "cpu", "CPUQuotaPerSecUSec", "%", milliCPUPercent)
	}
	add("pids", l.PIDs, "TasksMax", "pids", "TasksMax", "", 1)
	add("open_files", l.OpenFiles, "LimitNOFILE", "", "", "", 1)
	return out
}

// systemdLimitShell is ctl's check that the machine enforces the limits,
// made before anything changes.
const systemdLimitShell = `{{define "limits_preflight"}}{{if .FiniteLimits}}
# A setting this systemd does not know, or whose controller is missing, would
# be dropped, so ask before anything changes.
refuse_limit() {
	echo "limits.$1: this machine cannot enforce it, or does not say so: $2. Nothing was changed." >&2
	exit 1
}
require_limit() {
	case " $(cat {{.CgroupFS}}/cgroup.controllers 2>/dev/null) " in
		*" $2 "*) ;;
		*) refuse_limit "$1" "no $2 controller in the unified hierarchy at {{.CgroupFS}}" ;;
	esac
	case "$(systemctl show -p "$3" system.slice)" in
		"$3="*) ;;
		*) refuse_limit "$1" "its systemd has no $3" ;;
	esac
}
swap_accounting() {
	for f in {{.CgroupFS}}/*/memory.swap.max; do [ ! -e "$f" ] || return 0; done
	return 1
}
{{end}}{{template "open_files" .}}limits_preflight() {
{{- if .M.Limits}}{{with .M.Limits.OpenFiles}}
	check_open_files {{.Max}}
{{- end}}{{end}}
{{- range .Limits}}{{if and .Finite .Controller}}
	require_limit {{.Key}} {{.Controller}} {{.Property}}
{{- if eq .Key "swap"}}
	swap_accounting || refuse_limit swap "its kernel does not account for swap"
{{- end}}{{end}}{{end}}
	:
}
{{end}}`

// addSystemdLimits gives the ctl template what systemdLimitShell and the
// unit read.
func addSystemdLimits(h hostCtl, l *limits.Limits) {
	h["Limits"] = systemdLimits(l)
	h["FiniteLimits"] = len(l.Finite()) > 0
	h["CgroupFS"] = cgroupFS
}
