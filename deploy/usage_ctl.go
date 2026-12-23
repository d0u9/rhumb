package deploy

// awkSize is the awk function both usages below print bytes with.
const awkSize = `
	function size(n,  i) {
		for (i = 0; n >= 1024 && i < 4; i++) n /= 1024
		return sprintf(n == int(n) ? "%d%s" : "%.1f%s", n, substr("BKMGT", i + 1, 1))
	}`

// dockerUsageShell shows what each running container uses, its limits as the
// runtime holds them, and how often it was restarted. Reading them never
// fails the status.
const dockerUsageShell = `{{define "usage"}}usage() {
	ids=$(compose ps -q) || return 0
	[ -n "$ids" ] || return 0
	docker stats --no-stream --format '{{"table {{.Name}}\\t{{.CPUPerc}}\\t{{.MemUsage}}\\t{{.PIDs}}"}}' $ids || return 0
	docker inspect --format '{{"{{.Name}} {{.RestartCount}} {{.HostConfig.Memory}} {{.HostConfig.MemorySwap}} {{.HostConfig.NanoCPUs}} {{with .HostConfig.PidsLimit}}{{.}}{{else}}unset{{end}}"}}' $ids | awk '` + awkSize + `
	{
		swap = (($3 <= 0 || $4 <= 0) ? "unlimited" : size($4 - $3))
		printf "%s: restarted %d times; limits: memory %s, swap %s, cpus %s, pids %s\n", substr($1, 2), $2,
			($3 > 0 ? size($3) : "unlimited"), swap, ($5 > 0 ? $5 / 1000000000 : "unlimited"), ($6 == "unset" ? "not set" : $6 >= {{.MaxPIDs}} ? "unlimited" : $6)
	}' || return 0
}
{{end}}`

// systemdUsageShell shows the same of a unit. A value the manager does not
// report is left out.
const systemdUsageShell = `{{define "usage"}}usage() {
	systemctl show -p MemoryCurrent -p MemoryMax -p MemorySwapCurrent -p MemorySwapMax -p CPUUsageNSec -p CPUQuotaPerSecUSec -p TasksCurrent -p TasksMax -p NRestarts -p LoadState "$LABEL.service" | awk -F= '` + awkSize + `
	# An unset counter is "[not set]", or all bits set.
	function known(n) { return n ~ /^[0-9]+$/ && n < 18446744073709551615 }
	function limit(n, bytes) { return !known(n) ? "unlimited" : bytes ? size(n) : n }
	{ v[$1] = $2 }
	END {
		if (known(v["MemoryCurrent"])) print "memory: " size(v["MemoryCurrent"]) " of " limit(v["MemoryMax"], 1)
		if (known(v["MemorySwapCurrent"])) print "swap: " size(v["MemorySwapCurrent"]) " of " limit(v["MemorySwapMax"], 1)
		if (known(v["CPUUsageNSec"])) print "cpu: " int(v["CPUUsageNSec"] / 1000000000) "s used, " (v["CPUQuotaPerSecUSec"] ~ /^[0-9]/ ? "at most " v["CPUQuotaPerSecUSec"] " a second" : "unlimited")
		if (known(v["TasksCurrent"])) print "pids: " v["TasksCurrent"] " of " limit(v["TasksMax"], 0)
		if (v["LoadState"] == "loaded" && known(v["NRestarts"])) print "restarted " v["NRestarts"] " times"
	}' || return 0
}
{{end}}`
