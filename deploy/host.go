package deploy

import (
	"bytes"
	"cmp"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/internal/relpath"
)

type hostRuntime struct{}

func (hostRuntime) supports(m bundle.Manifest) bool {
	return m.Runtime == platform.Host && m.Host != nil
}

func (hostRuntime) build(m bundle.Manifest, src string, staged *stagedBundle, opt Options, prefix, tool string, sources buildSources) error {
	dst := staged.payload
	target, mgr, err := targetFor(m, opt)
	if err != nil {
		return err
	}
	svc, err := hostService(m)
	if err != nil {
		return err
	}
	if err := checkHost(mgr, m, svc, target); err != nil {
		return fmt.Errorf("service %q: %w", m.Service, err)
	}
	source, err := binarySourceFor(m, svc, opt, target)
	if err != nil {
		return err
	}
	if err := checkHostOutputs(svc, m); err != nil {
		return err
	}
	label := Label(m, prefix)
	if err := checkReplace(staged.destination, m, label, opt.Relabel && mgr.relabel()); err != nil {
		return err
	}
	tools, err := planTools(svc, target, opt)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "rhumb-host-binary-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	artifact, err := source.artifact(svc, target, opt, work, sources.releases)
	if err != nil {
		return err
	}
	if err := checkHostBinaryFiles(staged.destination, svc, source, artifact); err != nil {
		return err
	}
	if err := stageHostFiles(m, src, dst, svc); err != nil {
		return err
	}
	if artifact != "" {
		if err := copyFile(artifact, filepath.Join(dst, bundle.RuntimeDir, "bin", filepath.Base(artifact)), 0o755); err != nil {
			return err
		}
	}
	if err := tools.stage(dst, work, target, opt, sources.releases); err != nil {
		return err
	}
	assets, err := stageAssets(svc.Assets, filepath.Join(dst, bundle.RuntimeDir), sources.releases, sources.assets)
	if err != nil {
		return err
	}
	indexDigest, count, err := writeAssetIndex(dst, assets)
	if err != nil {
		return err
	}
	h := newHostCtl(m, svc, label, source, target, tool, mgr)
	h["AssetIndex"], h["AssetDigest"], h["AssetCount"] = assetChecksums, indexDigest, count
	if artifact != "" {
		h["CarriedBinary"] = shQuote(filepath.Base(artifact))
	}
	ctl, err := mgr.ctl(h)
	if err != nil {
		return err
	}
	staged.assets = assets
	staged.plan = hostPlan(m, svc, source, mgr, label)
	if err := os.WriteFile(filepath.Join(dst, "ctl"), ctl, 0o755); err != nil {
		return err
	}
	return recordHostFiles(staged)
}

// checkHost returns why svc cannot run on target as m says, or nil: what no
// manager could do, and what mgr cannot.
func checkHost(mgr manager, m bundle.Manifest, svc hostprogram.Service, target string) error {
	if err := m.Check(); err != nil {
		return err
	}
	if svc.Platform != "" && svc.Platform != target {
		return fmt.Errorf("its service is written differently for some platforms, and this is the one for %s: write platform: %s in the file of node %s, and export it again", svc.Platform, target, m.Node)
	}
	if m.Accounts[m.Account].UID == 0 && m.Account != "" {
		return fmt.Errorf("account %s is the superuser, whom no host program runs as", m.Account)
	}
	if m.Dir == "" && !platform.InPlace(mgr.name()) {
		return fmt.Errorf("nothing says where %s is installed: write dirs.host on node %s, or dir in its deploy, and export it again", m.Instance, m.Node)
	}
	return mgr.check(m, svc, target)
}

// homeCommands is where ctl link puts commands below the home of whoever runs it,
// when their node says nothing: what the XDG Base Directory Specification names for a
// user's own.
const homeCommands = "~/.local/bin"

func commandsDir(m bundle.Manifest) string { return cmp.Or(m.Commands, homeCommands) }

// commandsWord is that directory as a word of ctl, with SHIM_HOME for the home.
func commandsWord(m bundle.Manifest) string {
	if rest, below := strings.CutPrefix(commandsDir(m), "~/"); below {
		return `"$SHIM_HOME/"` + shQuote(rest)
	}
	return shQuote(m.Commands)
}

func recordHostFiles(staged *stagedBundle) error {
	err := fs.WalkDir(os.DirFS(staged.payload), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() || strings.ContainsAny(path, "\r\n") {
			return fmt.Errorf("invalid bundle file %q", path)
		}
		staged.managed = append(staged.managed, path)
		return nil
	})
	if err != nil {
		return err
	}
	list := strings.Join(staged.managed, "\n") + "\n"
	staged.managed = append(staged.managed, HostManagedFile)
	return os.WriteFile(filepath.Join(staged.payload, HostManagedFile), []byte(list), 0600)
}

// targetFor is the platform a host bundle is for and its service manager.
// The platform is given even when nothing manages services there.
func targetFor(m bundle.Manifest, opt Options) (string, manager, error) {
	target, err := platformFor(m, opt)
	if err != nil {
		return "", nil, err
	}
	mgr, err := managerFor(target, m.ServiceManager)
	return target, mgr, err
}

// platformFor is the GOOS/GOARCH a host bundle is for: the builder's
// choice, else the node's. The building machine's says nothing about the
// machine the bundle is for, so without either there is no bundle.
func platformFor(m bundle.Manifest, opt Options) (string, error) {
	target := cmp.Or(opt.Platform, m.Platform)
	if target == "" {
		return "", fmt.Errorf("node %q does not say its platform: write platform in its file, as os/arch, or give one for this build", m.Node)
	}
	return target, platform.Check(target)
}

// downloadFor is when a release is downloaded: the builder's choice, else
// the node's, else on the machine.
func downloadFor(m bundle.Manifest, opt Options) string {
	return cmp.Or(opt.Download, m.Download, DownloadInstall)
}

// checkHostBinaryFiles refuses a shipped file that the program the bundle
// carries would overwrite, --bin's too, and what the source cannot rebuild into dst.
func checkHostBinaryFiles(dst string, svc hostprogram.Service, source binarySource, artifact string) error {
	if artifact != "" {
		for _, name := range []string{svc.Binary.Name, filepath.Base(artifact)} {
			if slices.ContainsFunc(svc.Ships, func(ship string) bool { return strings.EqualFold(ship, name) }) {
				return fmt.Errorf("shipped file %q conflicts with the built executable", name)
			}
		}
	}
	return source.checkBundle(dst, svc)
}

func checkHostOutputs(svc hostprogram.Service, m bundle.Manifest) error {
	for _, name := range svc.EnvFiles {
		if relpath.CheckPath(name) != nil || slices.Contains([]string{"ctl", bundle.ManifestFile, HostManagedFile, bundle.RuntimeDir, assetMetadataDir}, strings.ToLower(name)) {
			return fmt.Errorf("invalid or reserved environment filename %q", name)
		}
	}
	for _, f := range m.Files {
		first, _, _ := strings.Cut(f.Path, "/")
		if strings.EqualFold(first, "bin") || strings.EqualFold(first, "var") || strings.EqualFold(first, bundle.RuntimeDir) {
			return fmt.Errorf("output %q conflicts with a reserved directory", f.Path)
		}
	}
	return m.CheckAssetOutputs(svc.Assets, "etc/"+assetMetadataDir)
}

func stageHostFiles(m bundle.Manifest, src, dst string, svc hostprogram.Service) error {
	if err := os.MkdirAll(filepath.Join(dst, bundle.RuntimeDir), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dst, bundle.RuntimeDir, "bin"), 0o755); err != nil {
		return err
	}
	for _, f := range m.Files {
		from, to := filepath.Join(src, f.Path), filepath.Join(dst, bundle.RuntimePath(f.Path))
		var err error
		switch {
		case slices.Contains(svc.EnvFiles, f.Path):
			err = copyEnvFile(from, to)
		case f.Executable:
			err = copyFile(from, to, 0o700)
		default:
			err = copyFile(from, to, 0o600)
		}
		if err != nil {
			return err
		}
	}
	if err := copyFile(filepath.Join(src, bundle.ManifestFile), filepath.Join(dst, bundle.ManifestFile), 0o600); err != nil {
		return err
	}
	for _, name := range svc.Ships {
		if err := copyFile(filepath.Join(src, hostprogram.ShipsDir, name), filepath.Join(dst, bundle.RuntimeDir, "bin", name), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (hostRuntime) describe(m bundle.Manifest, opt Options) Description {
	var d Description
	target, mgr, err := targetFor(m, opt)
	d.Platform = target
	if err != nil {
		d.Err = err
		return d
	}
	d.Manager = mgr.name()
	svc, err := hostService(m)
	if err != nil {
		d.Err = err
		return d
	}
	if err := checkHost(mgr, m, svc, d.Platform); err != nil {
		d.Err = fmt.Errorf("service %q: %w", m.Service, err)
	}
	if d.Err == nil {
		d.Err = checkHostOutputs(svc, m)
	}
	source, err := binarySourceFor(m, svc, opt, d.Platform)
	if err != nil {
		d.Err = err
		return d
	}
	if d.Err == nil {
		_, d.Err = planTools(svc, d.Platform, opt)
	}
	if d.Err == nil {
		prefix, err := labelPrefix(opt.LabelPrefix)
		if err != nil {
			d.Err = err
			return d
		}
		d.Plan = hostPlan(m, svc, source, mgr, Label(m, prefix))
	}
	d.Binary = source.describe(svc)
	return d
}

// manager is a host service manager: everything that differs between the
// systems a host bundle registers with. Each lives in its own file; generic
// code reaches it only through managerFor.
type manager interface {
	// registrations is what install registers under a label, and when that
	// starts the program.
	registrations(bundle.Manifest, string) []string
	// name is Description.Manager.
	name() string
	// check returns why the manager cannot run m's svc on platform, or nil.
	// It is the one list of refusals; Build and Describe both use it.
	check(m bundle.Manifest, svc hostprogram.Service, platform string) error
	// checkRun is the part of check on when m starts, on a schedule or
	// not, which holds for the schedule of a container too.
	checkRun(m bundle.Manifest) error
	// systemPath is the PATH a machine of this manager gives its own programs.
	// Whoever runs ctl may have another, which no service is to depend on.
	systemPath() string
	// relabel reports whether Options.Relabel may replace a bundle built
	// under another label prefix.
	relabel() bool
	// present is the shell condition that this manager runs the machine ctl
	// is on. It changes nothing.
	present() string
	// machine is how ctl tells whether the machine runs programs for arch.
	machine(arch string) machineCheck
	// ctl renders the bundle's control script.
	ctl(h hostCtl) ([]byte, error)
	// checkJob returns why the manager cannot start container on a schedule.
	checkJob(container *bundle.Container) error
	// job renders the shell with which the control script of a container has
	// this manager start it at the times of its schedule; see newJobCtl.
	job(h hostCtl) ([]byte, error)
	// searched is where leftovers looks.
	searched(Scan) string
	// leftovers lists the entries whose bundle is gone.
	leftovers(Scan) ([]Leftover, error)
	// unregister makes the running manager forget a leftover, before its
	// file is removed.
	unregister(Leftover) error
}

// machineCheck is the shell command that prints a machine's architecture, and
// the case patterns of what it prints: Runs where a program runs, and Maybe
// where the command cannot tell, which ctl says and then goes on.
type machineCheck struct{ Command, Runs, Maybe string }

// hostManagers is the only list of them: one for each name package platform
// lets a node write.
var hostManagers = map[string]manager{
	platform.Systemd: systemdManager{},
	platform.Launchd: launchdManager{},
}

// managerFor is the manager of a machine of target: the one its node writes,
// else the platform's default.
func managerFor(target, written string) (manager, error) {
	name, err := platform.ServiceManager(target, written)
	if err != nil {
		return nil, err
	}
	return hostManagers[name], nil
}

// hostCtl holds the values shared by host control scripts, computed once.
type hostCtl map[string]any

func executeHost(t *template.Template, h hostCtl) ([]byte, error) {
	var out bytes.Buffer
	err := t.Execute(&out, h)
	return out.Bytes(), err
}

func newHostCtl(m bundle.Manifest, svc hostprogram.Service, label string, source binarySource, platform, tool string, mgr manager) hostCtl {
	args := make([]string, len(svc.Command))
	for i, a := range svc.Command {
		args[i] = shellArg(a)
	}
	envFiles := make([]string, len(svc.EnvFiles))
	for i, f := range svc.EnvFiles {
		envFiles[i] = `"$ROOT/"` + shQuote(f)
	}
	// A command that ctl link offers is run by people who are not in the service's group.
	// They may enter the directories to it and run it. No file but the programs is theirs
	// to read: copy_one takes that from everyone else.
	dirMode, programMode := "0710", "0750"
	if len(svc.Expose) > 0 {
		dirMode, programMode = "0711", "0755"
	}
	tools, hasPackages := machineTools(m, svc, source), len(packageIDs(svc, source)) > 0
	if hasPackages {
		tools = append(tools, machineTool{"cmp", "true"})
	}
	dir := `"$HERE"`
	if m.Dir != "" {
		dir = shQuote(m.Dir)
	}
	_, arch, _ := strings.Cut(platform, "/")
	h := newRunCtl(m, label, tool, mgr)
	maps.Copy(h, hostCtl{
		"Platform": platform, "Machine": mgr.machine(arch),
		"PackageScript": packageScript(svc, source),
		"SystemPath":    mgr.systemPath(),
		"Settle":        settleSeconds,
		"RuntimeEnv": map[string]string{
			"HOME": "var", "XDG_DATA_HOME": "var/share", "XDG_CONFIG_HOME": "var/config", "XDG_STATE_HOME": "var/state", "XDG_CACHE_HOME": "var/cache",
		},
		"Storage": storageScript(m), "RuntimeDir": bundle.RuntimeDir, "Metadata": assetMetadataDir, "Managed": HostManagedFile, "Writer": toolWriter(tool),
		"Args": strings.Join(args, " "), "Expose": strings.Join(svc.Expose, " "),
		"EnvFiles": strings.Join(envFiles, " "), "Source": source.name(), "BinModule": source.module(svc, platform),
		"Requires":  strings.Join(quoteAll(svc.Requires), " "),
		"HookStart": shellArgs(svc.Hooks.Start), "HookStop": shellArgs(svc.Hooks.Stop),
		"Notice":       shellArgs(svc.Notice),
		"MachineTools": tools, "HasPackages": hasPackages, "Digest": true,
		"DirMode": dirMode, "ProgramMode": programMode,
		"Commands": commandsWord(m), "SharedCommands": path.IsAbs(m.Commands),
		"Dir": dir, "SelfSigned": selfSigned(m, svc), "BinDir": source.binDir(svc), "InstallBinary": source.install(svc, platform),
		"BinaryName": shQuote(svc.Binary.Name), "BinaryTarget": source.target(svc),
	})
	return h
}

// newRunCtl is what the shell of a service manager reads, for a host program and
// for the job of a container.
func newRunCtl(m bundle.Manifest, label, tool string, mgr manager) hostCtl {
	return hostCtl{
		"M": m, "Label": label, "Tool": tool, "BundleKey": toolBundleKey(tool), "RecordSuffix": recordSuffix,
		"Account": m.Account,
		"Manual":  m.Manual(), "Restart": restartOf(m), "StopSeconds": m.StopSeconds(),
		"Schedule": m.Schedule != nil, "ScheduleText": scheduleText(m),
		"Manager": mgr.name(), "ManagerPresent": mgr.present(),
	}
}

// jobStopMargin is how much longer than its container ctl has to end: it stops
// the container and then says how it ended.
const jobStopMargin = 10

// newJobCtl holds what manager.job reads. The shell it renders stands in a
// control script that has set DIR and LABEL and defines say_status and what
// belongs to it, and job_environment, which prints the environment of the job as
// NAME=VALUE lines. The job is ctl launch. The shell defines, for that script:
//
//	job_preflight VERB  stops a command this user or machine cannot do
//	job_plan VERB       asks approval of what install or uninstall changes
//	job_install         registers the job, and starts its schedule as start says
//	job_remove          stops it and takes the registration back
//	job_start VERB, job_stop, job_trigger
//	job_status          prints what the manager says of it
//	pause_schedule      keeps runs from beginning until job_install
//	resume_schedule     undoes it, unless job_install did; for an EXIT trap
//	job_logs            prints the last $LINES lines of what the job itself wrote
//
// and run_state, run_when and schedule_on, as runStateShell says.
func newJobCtl(m bundle.Manifest, label, tool string, mgr manager) hostCtl {
	h := newRunCtl(m, label, tool, mgr)
	h["Job"], h["JobStopSeconds"] = true, m.StopSeconds()+jobStopMargin
	return h
}

// selfSigned is the body of ctl's self_signed: what makes the service's
// self-signed pair when the configuration names it and it is missing.
func selfSigned(m bundle.Manifest, svc hostprogram.Service) string {
	c := svc.SelfSigned
	if c == nil {
		return ":"
	}
	var names []string
	seen := map[string]bool{}
	for _, p := range m.Ports {
		if p.Published != "" && !seen[p.Published] {
			seen[p.Published] = true
			names = append(names, p.Published)
		}
	}
	if len(names) == 0 {
		names = []string{m.Instance}
	}
	san := make([]string, len(names))
	for i, n := range names {
		san[i] = "DNS:" + n
	}
	var configs []string
	for _, f := range m.Files {
		configs = append(configs, `"$DIR/"`+shQuote(bundle.RuntimePath(f.Path)))
	}
	if len(configs) == 0 {
		return ":"
	}
	cert, key := `"$ROOT/var/"`+shQuote(c.Cert), `"$ROOT/var/"`+shQuote(c.Key)
	return strings.Join([]string{
		`check_parent ` + cert + `; check_parent ` + key,
		`cert=` + cert + `; key=` + key,
		`[ ! -L "$cert" ] && [ ! -L "$key" ] || fail_file "$cert or $key"`,
		`if [ -f "$cert" ] && [ -f "$key" ]; then return 0; fi`,
		`[ ! -e "$cert" ] && [ ! -e "$key" ] || fail_file "incomplete certificate pair"`,
		`grep -qF "$ROOT/var/"` + shQuote(c.Cert) + " " + strings.Join(configs, " ") + " || return 0",
		`command -v openssl >/dev/null 2>&1 || { echo "making the self-signed certificate needs openssl" >&2; exit 1; }`,
		`mkdir -p "$(dirname ` + cert + `)" "$(dirname ` + key + `)"`,
		`(umask 077; pair=$(mktemp -d "$ROOT/var/.pair.XXXXXXXX"); trap 'rm -rf "$pair"' EXIT`,
		`openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 -subj ` + shQuote("/CN="+names[0]) + ` -addext ` + shQuote("subjectAltName="+strings.Join(san, ",")) + ` -keyout "$pair/key" -out "$pair/cert" 2>/dev/null`,
		`chmod 600 "$pair/key" "$pair/cert"`,
		`if [ "$(id -u)" = 0 ]; then chown "$OWNER:$GROUP" "$pair/key" "$pair/cert"; fi`,
		`ln "$pair/key" "$key" && ln "$pair/cert" "$cert" || exit 1)`,
		`echo "made a self-signed certificate for ` + strings.Join(names, ", ") + `; its pin:"`,
		`openssl x509 -in ` + cert + ` -noout -fingerprint -sha256 | cut -d= -f2`,
	}, "\n\t")
}

const hostShell = callerShell + runStateShell + optionShell + protectedShell + assetShell + hostAssetShell + machineToolShell + baseToolShell + `{{define "check_manager"}}# check_manager stops a command that acts on the machine when another service
# manager runs it. Nothing has changed yet.
check_manager() {
	{{.ManagerPresent}} && return 0
	echo "this bundle registers with {{.Manager}}, which does not run this machine. Nothing was changed." >&2
	echo "Correct platform or service_manager in the node's file, then build the bundle again." >&2
	exit 1
}
# check_architecture stops an install whose program this machine cannot run.
check_architecture() {
	architecture=$({{.Machine.Command}})
	case "$architecture" in
{{- with .Machine.Runs}}
	{{.}}) return 0 ;;
{{- end}}
{{- with .Machine.Maybe}}
	{{.}})
		echo "this bundle is for {{$.Platform}}. This machine is $architecture, and ctl cannot tell whether it runs such programs: if the service does not start, correct platform in the node's file." >&2
		return 0
		;;
{{- end}}
	esac
	echo "this bundle is for {{.Platform}}, and this machine is $architecture. Nothing was changed." >&2
	echo "Correct platform in the node's file, then build the bundle again." >&2
	exit 1
}
case " install uninstall start stop restart status trigger logs link unlink " in *" ${1:-} "*) check_manager ;; esac
[ "${1:-}" != install ] || check_architecture
{{template "base_tools" .}}{{end}}{{define "requires"}}{{template "protected" .}}
{{.PackageScript}}
# SERVICE_PATH is the PATH of the program: its own bin and the system's
# directories. requires puts before those the directory of each program that
# whoever runs ctl finds elsewhere, so that the program runs the one they do.
SERVICE_PATH="$ROOT/bin:{{.SystemPath}}"
requires() {
	own_path= missing=
	for p in {{.Requires}}; do
		found=$(command -v "$p" 2>/dev/null) || found=
		case $found in
		'') missing="$missing $p"; continue ;;
		# Version managers keep such stand-ins in a directory of this name. One
		# finds the program by the home and settings of a person, which a service
		# does not have, and may run another version without a word.
		*/shims/*)
			echo "$p is $found, which picks a version by your own settings, and the program runs without them. Put the directory of the $p it stands for first on \$PATH and run ./ctl install again" >&2
			exit 1
			;;
		/*) ;;
		*) continue ;; # the shell has it built in, and so has every machine.
		esac
		case ":$own_path:$SERVICE_PATH:" in *":${found%/*}:"*) continue ;; esac
		own_path="$own_path:${found%/*}"
		echo "$p is in ${found%/*}, which goes on the PATH of the program" >&2
	done
	[ -z "$missing" ] || { echo "this bundle needs programs that are not on \$PATH:$missing; install them and run ./ctl install again" >&2; exit 1; }
	SERVICE_PATH="$ROOT/bin$own_path:{{.SystemPath}}"
}
# run_path gives a run in the foreground the PATH the installed service has.
# Before an install there is none, so it is the one install would give.
run_path() {
	installed_path=$(registered_path)
	if [ -n "$installed_path" ]; then SERVICE_PATH=$installed_path; else requires; fi
}{{end}}
{{define "host_takes"}}takes() {
	case "$1 $2" in
	'install --accept-external-storage' | 'install --accept-takeover' | 'uninstall --purge') ;;
	*) return 1 ;;
	esac
}{{end}}
{{define "notice"}}notice() {
	set -- {{.Notice}}
	[ $# -gt 0 ] && [ -x "$1" ] || return 0
{{if .SystemOwner}}	if [ "$(id -u)" = 0 ]; then
		[ "$OWNER" != root ] && become "$OWNER" "$@" || true
		return
	fi
{{end}}	"$@" || true
}{{end}}
{{define "install_binary"}}install_binary() {
	{{.InstallBinary}}
}{{end}}
{{define "copy_in"}}fail_file() {
	printf 'Refusing unsafe or unmanaged path: %s\n' "$1" >&2
	exit 1
}
check_path() {
	case "$2" in
		{{.RuntimeDir}}/var|{{.RuntimeDir}}/var/*) fail_file "$2";;
		{{.RuntimeDir}}/*|{{.Metadata}}/*) ;;
		*/*|{{.Managed}}) fail_file "$2";;
	esac
	case "/$2/" in */../*|*/./*|*//*) fail_file "$2";; esac
	path="$1/$2"
	while [ "$path" != "$1" ]; do
		[ ! -L "$path" ] || fail_file "$path"
		path=${path%/*}
	done
}
# An installed instance found away from DIR was moved. Running there would act
# on DIR, and install would start a new, empty instance.
check_home() {
	if [ -d "$HERE/{{.RuntimeDir}}/var" ] && ! [ "$HERE" -ef "$DIR" ]; then
		printf 'This instance belongs in %s but is in %s.\nMove it back, or set its dir to the new path and rebuild the bundle there.\n' "$DIR" "$HERE" >&2
		exit 1
	fi
}
# keep_changed copies a managed file that differs from the incoming one, or
# has none, before it is replaced or removed. Executables are not kept.
keep_changed() {
	case "$1" in {{.RuntimeDir}}/bin/*) return 0 ;; {{.RuntimeDir}}/*) ;; *) return 0 ;; esac
	[ -f "$DIR/$1" ] || return 0
	if [ -n "$2" ] && cmp -s "$2" "$DIR/$1"; then return 0; fi
	if [ -z "$KEPT" ]; then
		check_parent "$DIR/.{{.Tool}}-backup/x"
		mkdir -p "$DIR/.{{.Tool}}-backup"
		chmod 700 "$DIR/.{{.Tool}}-backup"
		KEPT=$(mktemp -d "$DIR/.{{.Tool}}-backup/XXXXXXXX")
		echo "Replaced configuration is kept in $KEPT"
	fi
	mkdir -p "$KEPT/$(dirname "$1")"
	cp -p "$DIR/$1" "$KEPT/$1"
}
check_files() {
	check_parent "$ROOT/var/data"
	[ "$HERE" = "$DIR" ] || review_takeover
	list={{.Managed}}
	[ -f "$HERE/$list" ] && [ ! -L "$HERE/$list" ] || fail_file "$HERE/$list"
	[ ! -L "$DIR/$list" ] || fail_file "$DIR/$list"
{{if .SystemOwner}}	check_unpacked
{{end}}
	[ ! -L "$ROOT" ] && [ ! -L "$ROOT/bin" ] && [ ! -L "$ROOT/var" ] || fail_file "$ROOT"
	while IFS= read -r f; do
		check_path "$HERE" "$f"
		check_path "$DIR" "$f"
		if [ ! -f "$HERE/$f" ]; then
{{if .AssetDigest}}			asset_fail "missing or invalid carried executable or configuration"
{{else}}			fail_file "$HERE/$f"
{{end}}		fi
		if [ -e "$DIR/$f" ] && [ "$DIR" != "$HERE" ] && ! { [ "$DIR/$f" = "$TARGET" ] && program_recorded; }; then
			[ -f "$DIR/$f" ] && grep -Fxq -- "$f" "$DIR/$list" || fail_file "$DIR/$f"
		fi
	done <"$HERE/$list"
}
copy_one() {
	parent=${2%/*}
	if [ ! -d "$parent" ]; then
{{if .SystemOwner}}		install -d -o "$OWNER" -g "$GROUP" -m 700 "$parent"
{{else}}		mkdir -p "$parent"
{{end}}	fi
	tmp=$(mktemp "${2%/*}/.install.XXXXXXXX")
	cp -p "$1" "$tmp"
	chmod go-rwx "$tmp"
{{if .SystemOwner}}	case "$2" in
		# The service may run its programs but not rewrite them.
		"$ROOT"/bin/*) chown "root:$GROUP" "$tmp"; chmod {{.ProgramMode}} "$tmp" ;;
		"$ROOT"/*) chown "$OWNER:$GROUP" "$tmp" ;;
		# The service user runs ctl for status and foreground runs.
		"$DIR/ctl") chown "root:$GROUP" "$tmp"; chmod 750 "$tmp" ;;
		*) chown root:root "$tmp" ;;
	esac
{{end}}	mv -f "$tmp" "$2"
}
copy_in() {
	[ "$HERE" != "$DIR" ] || return 0
	KEPT=
	instance_dir
{{if .SystemOwner}}	install -d -o root -g "$GROUP" -m {{.DirMode}} "$ROOT" "$ROOT/bin"
{{else}}	mkdir -p "$ROOT"
{{end}}	# Claim the incoming paths first, so an interrupted copy can be retried.
	claim=$(mktemp "$DIR/.install.XXXXXXXX")
	{ cat "$HERE/$list"; [ ! -f "$DIR/$list" ] || cat "$DIR/$list"; } | sort -u >"$claim"
	copy_one "$claim" "$DIR/$list"
	rm -f "$claim"
	while IFS= read -r f; do
		case "$DIR/$f" in "$TARGET"|"$TARGET.gz") continue;; esac
		from="$HERE/$f"
{{if .AssetDigest}}		[ "$f" = ctl ] || from="$ASSET_STAGE/$f"
{{end}}		keep_changed "$f" "$from"
		copy_one "$from" "$DIR/$f"
	done <"$HERE/$list"
	if [ -f "$DIR/$list" ]; then
		while IFS= read -r f; do
			check_path "$DIR" "$f"
			[ "$DIR/$f" != "$TARGET" ] || continue
			if ! grep -Fxq -- "$f" "$HERE/$list"; then
				keep_changed "$f" ''
				[ ! -f "$DIR/$f" ] || rm -f "$DIR/$f"
			fi
		done <"$DIR/$list"
	fi
	copy_one "$HERE/$list" "$DIR/$list"
	echo "installed into $DIR; $HERE may be deleted"
}{{end}}
{{define "prepare_binary"}}TARGET={{.BinaryTarget}}
NAME={{.BinaryName}}
BIN_STORE="$DIR/.rhumb-bin"
instance_dir() {
{{if .SystemOwner}}	install -d -o root -g "$GROUP" -m {{.DirMode}} "$DIR"
{{else}}	mkdir -p "$DIR"
{{end}}}
program_access() { {{if .SystemOwner}}as_root{{else}}:{{end}}; }
# binary_cleanup removes the temporary files of a replacement on every exit.
binary_cleanup() {
	PAYLOAD=
	BINARY_TMP=
	PUBLISH_TMP=
	trap 'if [ -n "$BINARY_TMP" ]; then rm -rf "$BINARY_TMP"; fi; if [ -n "$PUBLISH_TMP" ]; then rm -f "$PUBLISH_TMP"; fi{{if .AssetDigest}}; [ -z "${ASSET_STAGE:-}" ] || rm -rf "$ASSET_STAGE"{{end}}{{if .Schedule}}; resume_schedule{{end}}' EXIT
}
program_digest() { file_digest "$1" | cut -d' ' -f1; }
# program_matches FILE RECORD says whether FILE is the program RECORD describes.
program_matches() {
	[ -f "$1" ] && [ ! -L "$1" ] && [ -x "$1" ] && [ -f "$2" ] || return 1
	[ "$(program_digest "$1")" = "$(sed -n 's/^sha256 //p' "$2")" ]
}
# program_recorded says whether ctl downloaded the installed program. An
# interrupted replacement leaves its record as incoming.
program_recorded() {
	program_matches "$TARGET" "$BIN_STORE/current.record" || program_matches "$TARGET" "$BIN_STORE/incoming.record"
}
# check_owned refuses to replace a program ctl did not put there.
check_owned() {
	[ -e "$TARGET" ] || [ -L "$TARGET" ] || return 0
	program_recorded && return 0
	owned="{{.RuntimeDir}}/bin/$NAME"
	[ -f "$DIR/{{.Managed}}" ] && grep -Fxq -e "$owned" -e "$owned.gz" "$DIR/{{.Managed}}" || fail_file "$TARGET"
}
{{with .BinModule}}{{.}}
{{end}}prepare_binary() {
	binary_cleanup
{{if .BinModule}}	bin_open
	bin_select
	bin_prepare "$SLOT"
{{else}}	if [ -z "$TARGET" ]; then install_binary; return; fi
	if [ "$TARGET" = "$ROOT/bin/$NAME" ] && [ "$HERE" != "$DIR" ] && [ -e "$INPUT/bin/$NAME" ]; then
		PAYLOAD="$INPUT/bin/$NAME"
	elif [ "$TARGET" = "$ROOT/bin/$NAME" ] && [ -f "$INPUT/bin/$NAME.gz" ]; then
		command -v gzip >/dev/null 2>&1 || { echo "unpacking $NAME needs gzip" >&2; exit 1; }
		BINARY_TMP=$(mktemp -d)
		gzip -dc "$INPUT/bin/$NAME.gz" > "$BINARY_TMP/$NAME"
		PAYLOAD="$BINARY_TMP/$NAME"
		# Whether it may run is not asked here: the temporary directory of a machine
		# may let nothing run, and it is made executable where it is published.
		[ ! -s "$PAYLOAD" ] || return 0
	elif [ -f "$TARGET" ] && [ -s "$TARGET" ] && [ -x "$TARGET" ]; then
		return
	fi
	if [ -d "$TARGET" ]; then
		printf 'Executable path is a directory: %s\n' "$TARGET" >&2
		exit 1
	fi
	[ -n "$PAYLOAD" ] && [ -f "$PAYLOAD" ] && [ -s "$PAYLOAD" ] && [ -x "$PAYLOAD" ] && return
	printf 'Missing executable. Put it at %s and run ./ctl install again.\n' "$TARGET" >&2
	exit 1
{{end}}}
stage_binary() {
	[ -n "$PAYLOAD" ] || return 0
	check_owned
	{{if .SystemOwner}}install -d -o root -g "$GROUP" -m {{.DirMode}} "$ROOT/bin"
{{else}}mkdir -p "$ROOT/bin"
{{end}}	PUBLISH_TMP=$(mktemp "$ROOT/bin/.binary.XXXXXXXX")
	install -m {{if .SystemOwner}}{{.ProgramMode}} -o root -g "$GROUP"{{else}}755{{end}} "$PAYLOAD" "$PUBLISH_TMP"
}
publish_binary() {
{{if .SystemOwner}}	# One that stays as it is may have been installed when nobody else was to run it.
	if [ "$TARGET" = "$ROOT/bin/$NAME" ] && [ -f "$TARGET" ] && [ ! -L "$TARGET" ]; then chmod {{.ProgramMode}} "$TARGET"; fi
{{end}}	[ -n "$PUBLISH_TMP" ] || return 0
	mv -f "$PUBLISH_TMP" "$TARGET"
	PUBLISH_TMP=
{{if .BinModule}}	bin_finish
{{if .SystemOwner}}	label_programs
{{end}}{{end}}}{{end}}
{{define "self_signed"}}self_signed() {
	{{.SelfSigned}}
}{{end}}
{{define "environment"}}# env_files prints the environment files, one a line.
env_files() { set -- {{.EnvFiles}}; for a; do printf '%s\n' "$a"; done; }
# load_env FILE exports the variables of a file of env_files as a service
# manager reads them: each value between double quotes, and a \ before a
# character that would mean something there. Nothing in it is run.
load_env() {
	while IFS= read -r line; do
		value=${line#*=\"}
		value=$(printf '%s.' "${value%\"}" | LC_ALL=C sed 's/\\\(.\)/\1/g')
		export "${line%%=*}=${value%.}"
	done <"$1"
}
# service_environment gives what runs next the directory and the environment of
# the installed service, whoever asks.
service_environment() {
{{range $key, $dir := .RuntimeEnv}}	export {{$key}}="$ROOT/{{$dir}}"
{{end}}	mkdir -p "$ROOT/var"; cd "$ROOT/var"
	run_path
	export PATH="$SERVICE_PATH"
	IFS='
'
	for f in $(env_files); do load_env "$f"; done
	unset IFS
}
# launch becomes the program.
launch() {
	service_environment
	set -- {{.Args}}
	exec "$@"
}
{{- if or .HookStart .HookStop}}
# run_hook start|stop becomes that hook. One whose program is missing or empty is
# left out.
run_hook() {
	service_environment
	case $1 in
	start) set -- {{.HookStart}} ;;
	stop) set -- {{.HookStop}} ;;
	*) return 2 ;;
	esac
	if [ $# -gt 0 ] && [ -s "$1" ]; then exec "$@"; fi
}
{{- end}}{{end}}
{{define "command_line"}}command_line() { set -- {{.Args}}; for a; do printf '%s\n' "$a"; done; }{{end}}
{{define "unlink_shims"}}# LINKS lists every command link has put somewhere, whoever ran it and wherever the
# node's file said then.
LINKS="$DIR/.{{.Tool}}-links"
linked() {
 [ ! -f "$LINKS" ] || cat "$LINKS"
 for name in $EXPOSE; do printf '%s\n' "$SHIMS/$name"; done
}
plan_unlink_shims() {
 while IFS= read -r file; do [ -z "$file" ] || plan_restore "$file"; done <<EOF
$(linked | sort -u)
EOF
}
unlink_shims() {
 while IFS= read -r file; do [ -z "$file" ] || guard_restore "$file"; done <<EOF
$(linked | sort -u)
EOF
 rm -f "$LINKS"
}{{end}}
{{define "link"}}link() {
 [ -d "$DIR" ] || { echo "Nothing is installed in $DIR yet. Run ./ctl install first." >&2; exit 1; }
{{- if not .SystemOwner}}
 if [ -e "$SHIMS" ] && [ ! -w "$SHIMS" ]; then echo "You may not write $SHIMS, where the node's file puts commands. Nothing was changed." >&2; exit 1; fi
{{- end}}
 shim_owner={{if .SystemOwner}}"$SHIM_OWNER:$SHIM_GROUP"{{else}}current{{end}}
 for name in $EXPOSE; do plan_write "$SHIMS/$name" 0755 "$shim_owner"; done
 approve_changes
 [ -n "$EXPOSE" ] || return 0
 if [ ! -d "$SHIMS" ]; then
{{if .SystemOwner}}	install -d -o "$SHIM_OWNER" -g "$SHIM_GROUP" -m 755 "$SHIMS"
{{else}}	mkdir -p "$SHIMS"
{{end}} fi
 # Listed first, so that one an interruption leaves is still taken off.
 (umask 077; linked | sort -u >"$LINKS.new")
 mv -f "$LINKS.new" "$LINKS"
 for name in $EXPOSE; do
  printf '#!/bin/sh\n%s\nexec "%s/%s" "$@"\n' "$MARK" "$BIN" "$name" | guard_write "$SHIMS/$name" 0755 "$shim_owner"
 done
{{- if .SystemOwner}}
 echo "The commands are in $SHIMS, which has to be on the \$PATH of whoever uses them."
{{- else}}
 case ":$PATH:" in *":$SHIMS:"*) ;; *) echo "$SHIMS is not on your \$PATH; put it there to use the commands." >&2 ;; esac
{{- end}}
}{{end}}`
