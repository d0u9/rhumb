package deploy

import (
	"fmt"

	"github.com/d0u9/rhumb/internal/limits"
)

// maxLinuxPIDs is the most processes Linux can have, its PID_MAX_LIMIT, and
// so the largest limit on them its cgroups take.
const maxLinuxPIDs = 4 << 20

// checkCgroupLimits returns why the cgroups that containers and units both
// run in cannot hold a program to l, or nil. The kernel refuses such a value
// only once the program starts, and a service manager goes on without it.
func checkCgroupLimits(l *limits.Limits) error {
	if l != nil && l.PIDs.Finite() && l.PIDs.Max > maxLinuxPIDs {
		return fmt.Errorf("limits.pids: Linux has at most %d processes; write a lower limit, or %s", maxLinuxPIDs, limits.Unlimited)
	}
	return nil
}

// openFilesShell is ctl's check that the machine lets a process have as many open
// files. A container runtime fails to start a program with more, and systemd gives it
// fewer without a word. The file is not there when the containers of this machine run
// in another one.
const openFilesShell = `{{define "open_files"}}{{if .M.Limits}}{{if .M.Limits.OpenFiles}}
check_open_files() {
	most=$(cat /proc/sys/fs/nr_open 2>/dev/null) || return 0
	[ "$1" -le "$most" ] || {
		echo "limits.open_files: this machine gives a process at most $most (fs.nr_open), and the instance asks for $1. Nothing was changed." >&2
		exit 1
	}
}
{{end}}{{end}}{{end}}`
