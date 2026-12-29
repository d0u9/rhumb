package deploy

import (
	"strings"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/platform"
)

// confinement is what of a container depends on how the runtime of its machine
// keeps containers apart from it. The compose file cannot tell, so ctl asks.
type confinement struct {
	// Users says what in the instance is a user number of the machine.
	Users []string
	// Machine says what only the machine's own kernel can keep, which a container in
	// a virtual machine is not under.
	Machine []string
	// Networks are those the container is a member of.
	Networks []string
	// NodeNetwork is set when the container uses the machine's own network.
	NodeNetwork bool
	// NodeGateway is where the container dials a program on the machine's own
	// network, or empty.
	NodeGateway string
	// Outside are the mounts of what is not the instance's own.
	Outside []bundle.Mount
	// Placed is each file install places in a directory a container mounts.
	Placed []placedFile
	// Labelled is set when the service itself says how SELinux treats the container.
	Labelled bool
}

// placedFile is a file and the mounted directory of the instance it is below.
type placedFile struct{ Dir, File string }

// Any reports whether the instance depends on what the runtime answers.
func (c confinement) Any() bool {
	return len(c.Users) > 0 || len(c.Networks) > 0 || c.NodeNetwork || c.NodeGateway != "" || len(c.Placed) > 0 || len(c.Outside) > 0 && !c.Labelled
}

func confinementOf(m bundle.Manifest) confinement {
	var out confinement
	c := m.Container
	if c.User != "" {
		out.Users = append(out.Users, "account ("+c.User+")")
	}
	for _, mount := range c.Mounts {
		if mount.Owner != "" {
			out.Machine = append(out.Machine, "owner of the mount at container path "+mount.Target)
		}
		if mount.Propagation != "" {
			out.Machine = append(out.Machine, "propagation of the mount at container path "+mount.Target)
		}
		if mount.Owner != "" {
			out.Users = append(out.Users, "owner of the mount at container path "+mount.Target+" ("+mount.Owner+")")
		}
		switch {
		case !c.InRuntime(mount.Source):
			out.Outside = append(out.Outside, mount)
		case mount.Create && !mount.State:
			for _, f := range m.Files {
				file := c.PlaceOf(f)
				if strings.HasPrefix(file, mount.Source+"/") {
					out.Placed = append(out.Placed, placedFile{mount.Source, file})
				}
			}
		}
	}
	for _, n := range m.Memberships {
		out.Networks = append(out.Networks, n.Network)
	}
	if m.NetworkOf == platform.NodeNetwork {
		out.NodeNetwork = true
		out.Machine = append(out.Machine, "network_of: "+m.NetworkOf)
	}
	if out.NodeGateway = m.NodeGateway; out.NodeGateway != "" {
		out.Machine = append(out.Machine, "dialling a program of the machine at "+out.NodeGateway)
	}
	out.Labelled = len(c.Privileges.Labels()) > 0
	return out
}

// sharedLabel has Docker label an instance's own files as those of any container,
// each time the container starts. It does nothing where SELinux does not confine
// containers.
const sharedLabel = "z"

// dockerConfineShell is confine_preflight, which stops before anything changes when
// the runtime keeps containers apart in a way the instance cannot run with, and
// confine_files, which lets a running container read what install has just placed.
const dockerConfineShell = `{{define "confine"}}{{with .Confine}}{{- if and .Outside (not .Labelled)}}
# container_label process|file prints the label SELinux gives containers, or their files.
container_label() {
	policy=$(sed -n 's/^SELINUXTYPE=//p' /etc/selinux/config 2>/dev/null) || return 0
	sed -n "s/^$1 *= *\"\(.*\)\"/\1/p" "/etc/selinux/$policy/contexts/lxc_contexts" 2>/dev/null || :
}
# check_mount SOURCE ACCESS asks the policy whether a container may read or write what
# is outside the instance. ctl does not label that: it is another program's too.
check_mount() {
	[ -e "$1" ] || return 0
	label=$(stat -L -c %C "$1")
	what=file
	if [ -d "$1" ]; then what=dir; elif [ -S "$1" ]; then what=sock_file; elif [ -c "$1" ]; then what=chr_file; elif [ -b "$1" ]; then what=blk_file; fi
	if [ "$what" = sock_file ]; then set -- "$1" write; fi
	! selinux_check_access "$container" "$label" "$what" "$2" 2>/dev/null || return 0
	pattern=$(printf '%s' "$1" | sed 's/[].[*^$+?(){}|\\]/\\&/g')
	cat >&2 <<EOF
SELinux keeps containers from this mount ($2, label $label): host path $1
Nothing was changed. If it is there for containers to use, label it once, then run this again:

  sudo semanage fcontext -a -t $(container_label file | cut -d: -f3) '$pattern(/.*)?'
  sudo restorecon -R '$1'

If it belongs to the system, such as a socket, do not. Write security_opt: [label=disable]
under container.privileges instead, which has SELinux let this container alone.
EOF
	exit 1
}
{{- end}}
confine_preflight() {
{{- if .Machine}}
	own_kernel || {
		echo "containers here run in a virtual machine, which does not pass on these: "{{q (join .Machine)}}". Leave them out. Nothing was changed." >&2
		exit 1
	}
{{- end}}
{{- if .Any}}
	security=$(runtime_security) || {
		echo "this machine's container runtime does not say how it keeps containers apart (docker info). Nothing was changed." >&2
		exit 1
	}
{{- end}}
{{- if .Users}}
	case $security in
	*name=rootless* | *name=userns*)
		echo "the container runtime here gives containers user numbers of their own, so these do not mean the machine's: "{{q (join .Users)}}". Use a runtime that does not, or leave them out. Nothing was changed." >&2
		exit 1
		;;
	esac
{{- end}}
{{- if .Networks}}
	case $security in
	*name=rootless*)
		echo "the container runtime here is rootless, and cannot put a container on a network of the machine: "{{q (join .Networks)}}". Nothing was changed." >&2
		exit 1
		;;
	esac
{{- end}}
{{- if .NodeNetwork}}
	case $security in
	*name=rootless*)
		echo "the container runtime here is rootless, and cannot give a container the machine's own network. Nothing was changed." >&2
		exit 1
		;;
	esac
{{- end}}
{{- if .NodeGateway}}
	case $security in
	*name=rootless*)
		echo "the container runtime here is rootless, so this container does not reach the machine's own programs at "{{q .NodeGateway}}". Nothing was changed." >&2
		exit 1
		;;
	esac
{{- end}}
{{- if and .Outside (not .Labelled)}}
	case $security in
	*name=selinux*)
		container=$(container_label process)
		if [ -z "$container" ] || ! command -v selinux_check_access >/dev/null 2>&1; then
			echo 'SELinux confines containers here, and ctl cannot ask it whether they may use the mounts outside the instance (selinux_check_access).' >&2
			return 0
		fi
{{- range .Outside}}
		check_mount {{q .Source}} {{if .ReadOnly}}read{{else}}write{{end}}
{{- end}}
		;;
	esac
{{- end}}
	:
}
{{- if .Placed}}
# label_placed DIR FILE gives FILE the label of DIR. Where the filesystem has one label
# for all of it, the two are the same already and none can be set. The files are in
# place by now, so a failure is told and the container still started, which labels them.
label_placed() {
	[ "$(stat -c %C "$1")" != "$(stat -c %C "$2")" ] || return 0
	chcon --reference="$1" "$2" || echo "SELinux: host path $2 has no label for containers yet; one that runs already may not read it until ./ctl restart" >&2
}
{{- end}}
confine_files() {
{{- if .Placed}}
	case $security in
	*name=selinux*)
		# The runtime labelled each directory as the container started. What the
		# container wrote there has its label, and may not be this user's to change.
{{- range .Placed}}
		label_placed {{q .Dir}} {{q .File}}
{{- end}}
		;;
	esac
{{- end}}
	:
}
{{end}}{{end}}`
