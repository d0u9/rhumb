package deploy

import (
	"strings"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
)

// machineTool is a program ctl install runs that not every machine has.
type machineTool struct {
	Name string
	// When is the shell condition under which this install needs it.
	When string
}

// machineTools is every one a bundle of m may need. What the service itself needs is
// its requires.
func machineTools(m bundle.Manifest, svc hostprogram.Service, source binarySource) []machineTool {
	tools := source.machineTools(svc)
	if c := svc.SelfSigned; c != nil {
		cert := `"$ROOT/var/"` + shQuote(c.Cert)
		var configs []string
		for _, f := range m.Files {
			configs = append(configs, `"$HERE/"`+shQuote(bundle.RuntimePath(f.Path)))
		}
		if len(configs) > 0 {
			tools = append(tools, machineTool{"openssl", `[ ! -f ` + cert + ` ] && grep -qF ` + cert + ` ` + strings.Join(configs, " ")})
		}
	}
	return tools
}

// toolsPlan is the line of a plan that names tools, or nothing.
func toolsPlan(tools []machineTool) []string {
	if len(tools) == 0 {
		return nil
	}
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.Name
	}
	return []string{"Installing may need on host: " + strings.Join(names, ", ")}
}

// downloadTools are what ctl downloads rel with, once no slot has it.
func downloadTools(rel hostprogram.Release) []machineTool {
	const absent = "! bin_have"
	tools := []machineTool{{"curl", absent}}
	if !rel.Archive() {
		return tools
	}
	tools = append(tools, machineTool{"tar", absent})
	// Other tars unpack by themselves.
	if program := rel.Unpacker(); program != "" {
		tools = append(tools, machineTool{program, absent + " && tar --version 2>/dev/null | grep -q GNU"})
	}
	return tools
}

// machineToolShell is check_tools, which stops an install before it changes anything
// when a program is missing that it would come to need.
const machineToolShell = `{{define "machine_tools"}}{{if .MachineTools}}# check_tools stops an install that would come to need a program this machine lacks.{{if .HasPackages}}
# The system packages come first, since they may bring it.{{end}}
check_tools() {
	missing=
{{- range .MachineTools}}
	if {{.When}}; then command -v {{.Name}} >/dev/null 2>&1 || missing="$missing {{.Name}}"; fi
{{- end}}
	[ -z "$missing" ] || {
		echo "installing this needs programs that are not on \$PATH:$missing. {{if .HasPackages}}Nothing but the system packages was changed.{{else}}Nothing was changed.{{end}}" >&2
		exit 1
	}
}
{{end}}{{end}}`

// baseToolShell is check_base_tools, for the utilities every ctl runs that a minimal
// system leaves out. Without one of them ctl would go wrong without stopping: a file it
// cannot compare counts as changed. cmp alone is not needed before the system packages of
// a service are installed, which may bring it: check_tools looks for it then.
const baseToolShell = `{{define "base_tools"}}# check_base_tools stops an install or a check on a machine without the utilities ctl runs.
check_base_tools() {
	missing=
	for tool in awk{{if not .HasPackages}} cmp{{end}} find grep sed{{if .SystemOwner}} getent{{end}}; do command -v "$tool" >/dev/null 2>&1 || missing="$missing $tool"; done
{{- if .Digest}}
	command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1 || missing="$missing sha256sum"
{{- end}}
	[ -z "$missing" ] || {
		echo "ctl needs programs that are not on \$PATH:$missing. Nothing was changed." >&2
		exit 1
	}
}
case ${1:-} in install | check) check_base_tools ;; esac
{{end}}`
