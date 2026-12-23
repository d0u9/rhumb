package deploy

// dockerUsageShell shows what each running container uses, its limits as the
// runtime holds them, and how often it was restarted. Reading them never
// fails the status.
const dockerUsageShell = `{{define "usage"}}usage() {
	ids=$(compose ps -q) || return 0
	[ -n "$ids" ] || return 0
	docker stats --no-stream $ids || return 0
	docker inspect --format '{{"{{.Name}}: RestartCount={{.RestartCount}} Memory={{.HostConfig.Memory}} MemorySwap={{.HostConfig.MemorySwap}} NanoCPUs={{.HostConfig.NanoCPUs}} PidsLimit={{json .HostConfig.PidsLimit}}"}}' $ids || return 0
}
{{end}}`
