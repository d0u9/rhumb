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
