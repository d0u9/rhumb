package deploy

// dockerShell is everything ctl asks of the container runtime. The control
// script calls these functions and never the runtime itself, so another
// runtime is another file with the same functions, plus its own
// limits_preflight and container_usage.
//
// RUNTIME is the runtime's command, which a service's own scripts are given.
const dockerShell = `{{define "runtime"}}RUNTIME=docker
COMPOSE=${COMPOSE:-docker compose}
# compose_with FILE ARGS... runs compose on FILE, and compose on the
# instance's own.
compose_with() {
	compose_file=$1; shift
	$COMPOSE --project-directory "$DIR" -f "$compose_file" "$@"
}
compose() { compose_with "$DIR/compose.yaml" "$@"; }

{{if .M.Memberships}}# version_reaches HAVE WANT compares the numbers of two versions, whatever
# a distribution adds after them.
version_reaches() {
	awk -v have="${1#v}" -v want="$2" 'BEGIN {
		if (have !~ /^[0-9]+[.][0-9]+/) exit 1
		split(have, h, /[^0-9]+/); split(want, w, /[^0-9]+/)
		for (i = 1; i <= 3; i++) if (h[i] + 0 != w[i] + 0) exit !(h[i] + 0 > w[i] + 0)
	}'
}
require_version() {
	version_reaches "$2" "$3" || {
		echo "a container on network {{(index .M.Memberships 0).Network}} needs $1 $3 or later, and this machine has ${2:-none that answers}. Nothing was changed." >&2
		exit 1
	}
}
{{end}}# runtime_preflight stops before anything changes when the runtime here is too
# old for what the compose file says.
runtime_preflight() {
{{- if .M.Memberships}}
	have=$(docker version --format '{{"{{.Server.Version}}"}}') || have=
	require_version Docker "$have" {{.MinDocker}}
	have=$($COMPOSE version --short) || have=
	require_version 'Docker Compose' "$have" {{.MinCompose}}
{{- end}}
	:
}

network_exists() { docker network inspect "$1" >/dev/null 2>&1; }
# network_create NAME SUBNET [GATEWAY]
network_create() { docker network create --subnet "$2" ${3:+--gateway "$3"} "$1" >/dev/null; }
# network_fits NAME SUBNET says whether the network has that range.
network_fits() {
	docker network inspect --format '{{"{{range .IPAM.Config}}{{println .Subnet}}{{end}}"}}' "$1" | grep -Fxq -- "$2"
}
{{if .M.Memberships}}# A member network leads containers onto a network of the machine through
# DEVICE, each with an address of its own there.
device_exists() { [ -e "/sys/class/net/$1" ]; }
# member_network_create NAME SUBNET GATEWAY DEVICE
member_network_create() {
	docker network create -d macvlan -o parent="$4" --subnet "$2" --gateway "$3" "$1" >/dev/null
}
# member_network_fits NAME SUBNET GATEWAY DEVICE
member_network_fits() {
	[ "$(docker network inspect --format '{{"{{.Driver}} {{.Options.parent}}{{range .IPAM.Config}} {{.Subnet}} {{.Gateway}}{{end}}"}}' "$1")" = "macvlan $4 $2 $3" ]
}
{{end}}
image_exists() { docker image inspect "$1" >/dev/null 2>&1; }
image_pull() { docker pull "$1"; }
# image_volumes IMAGE prints each path the image keeps in a volume.
image_volumes() {
	docker image inspect --format '{{"{{range $path, $_ := .Config.Volumes}}{{println $path}}{{end}}"}}' "$1"
}
container_names() { docker container ls -a --format '{{"{{.Names}}"}}'; }
# container_mounts CONTAINER prints the kind, source and target of each mount.
container_mounts() {
	docker container inspect --format '{{"{{range .Mounts}}{{println .Type .Source .Destination}}{{end}}"}}' "$1"
}
# container_state CONTAINER prints "running" and what names this start of it,
# "restarting", or "ended" and its exit code.
container_state() (
	state=$(docker container inspect --format '{{"{{.State.Status}} {{.State.ExitCode}} {{.RestartCount}}/{{.State.StartedAt}}"}}' "$1") || exit 1
	set -- ${state:-unknown 1 0}
	case $1 in
	running | paused | removing) echo "running $3" ;;
	restarting) echo restarting ;;
	*) echo "ended $2" ;;
	esac
)
# container_usage ID... shows what each running container uses, its limits as
# the runtime holds them, and how often it was restarted.
container_usage() {
	docker stats --no-stream "$@" || return 0
	docker inspect --format '{{"{{.Name}}: RestartCount={{.RestartCount}} Memory={{.HostConfig.Memory}} MemorySwap={{.HostConfig.MemorySwap}} NanoCPUs={{.HostConfig.NanoCPUs}} PidsLimit={{json .HostConfig.PidsLimit}}"}}' "$@" || return 0
}
{{end}}`

// The first releases that give a container a default route of its choice:
// gw_priority.
const (
	minDocker  = "28.0.0"
	minCompose = "2.33.1"
)
