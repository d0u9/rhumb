package migrate

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/target"
)

// migrationMountsFormat prints one mount a line: container, type, source and
// path in the container.
const migrationMountsFormat = `'{{$n := .Name}}{{range .Mounts}}{{$n}}|{{.Type}}|{{.Source}}|{{.Destination}}{{"\n"}}{{end}}'`

// The two kinds of move a node migration is. The inventory cannot tell them
// apart, so the operator names one when the migration starts.
const (
	// Relocate moves the same machine somewhere else: its disks,
	// Docker volumes and bind paths come along.
	Relocate = "relocate"
	// Replace moves the node onto another machine, which starts
	// empty: the data travels as an archive.
	Replace = "replace"
)

var Scenarios = []struct{ ID, Label, Detail string }{
	{Relocate, "Relocate this machine", "Same hardware at a new place; data stays on its disks"},
	{Replace, "Replace with a new machine", "Old hardware retires; data is archived and imported"},
}

func parseMigrationScenario(value string) (string, error) {
	switch value {
	case Relocate, Replace:
		return value, nil
	case "":
		return Relocate, nil
	}
	return "", fmt.Errorf("migration scenario %q: want %s or %s", value, Relocate, Replace)
}

// migrationProcedure is what the report's operator steps need beyond the
// change analysis: each runtime instance on the moved node, before and after.
type migrationProcedure struct {
	Scenario             string
	OldBundle, NewBundle string
	OldAddresses         []string
	NewAddresses         []string
	Old, New             []migrationRuntime
	// Pair maps an old runtime instance ID to its new one.
	Pair  map[string]string
	Probe []migrationProbe
}

// migrationRuntime is one authored service instance the moved node runs.
type migrationRuntime struct {
	Service, Instance string
	Job               bool // no ports: a consumer, stopped first and started last
	// Dir is the directory a bundle's ctl manages the instance in, and Stop
	// the verb that stops it there: for a container the one that removes it,
	// since its name would be taken. Its data stays. Both are empty without a
	// manifest.
	Dir, Stop string
	// Export is where an export of the node alone puts the instance.
	Export string
}

// migrationProbe is one address a client dials after the move.
type migrationProbe struct {
	Route, Address, Network, Instance string
	Port                              int
}

func buildMigrationProcedure(before, after engine.Loaded, oldID, newID, root, secrets string, scenario string, renames map[string]string) migrationProcedure {
	scenario, _ = parseMigrationScenario(scenario)
	p := migrationProcedure{
		Scenario:     scenario,
		OldBundle:    "migration-old-" + oldID,
		NewBundle:    "migration-new-" + newID,
		OldAddresses: migrationNodeAddresses(before, oldID),
		NewAddresses: migrationNodeAddresses(after, newID),
		Pair:         map[string]string{},
	}
	p.Old = migrationRuntimes(before, oldID, root, secrets, true)
	p.New = migrationRuntimes(after, newID, root, secrets, false)
	for _, old := range p.Old {
		next := old.Instance
		if renamed := renames[old.Instance]; renamed != "" {
			next = renamed
		}
		p.Pair[old.Instance] = next
	}
	owned := map[string]bool{}
	for _, run := range p.New {
		owned[run.Instance] = true
	}
	seen := map[string]bool{}
	for edge := range after.Derived.Edges() {
		if !owned[edge.To.Instance] {
			continue
		}
		probe := migrationProbe{Route: edge.Route, Address: edge.Address, Network: edge.Network, Instance: edge.To.Instance, Port: edge.Port}
		key := fmt.Sprintf("%s|%s|%d", probe.Address, probe.Network, probe.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		p.Probe = append(p.Probe, probe)
	}
	slices.SortFunc(p.Probe, func(a, b migrationProbe) int {
		return cmp.Or(cmp.Compare(a.Network, b.Network), cmp.Compare(a.Address, b.Address), cmp.Compare(a.Port, b.Port))
	})
	return p
}

func migrationNodeAddresses(l engine.Loaded, nodeID string) []string {
	for _, node := range l.Inv.Nodes {
		if node.ID != nodeID {
			continue
		}
		var out []string
		for _, name := range slices.Sorted(maps.Keys(node.Networks)) {
			out = append(out, name+" "+node.Networks[name])
		}
		return out
	}
	return nil
}

// migrationRuntimes lists runtime instances in stop order (jobs first) or
// start order (jobs last): a job commonly reads what a listening service
// holds.
func migrationRuntimes(l engine.Loaded, nodeID, root, secrets string, stopping bool) []migrationRuntime {
	r := engine.Renderer{Data: l, RootPath: root, Secrets: engine.SecretsAt(secrets)}
	var out []migrationRuntime
	for _, item := range target.List(l.Resolved, l.Derived) {
		if item.Node != nodeID || !item.Deploys() || item.Broken != "" {
			continue
		}
		run := migrationRuntime{
			Service:  item.Service,
			Instance: item.Instance,
			Job:      migrationListenerless(l, nodeID, item.Instance),
		}
		run.Dir, run.Stop = migrationBundleHome(r, item, secrets)
		source := filepath.Dir(engine.ManifestPath(item.Node, item.Service, item.Instance))
		run.Export = engine.FileExport.Destinations(l, []string{source})[0]
		out = append(out, run)
	}
	slices.SortStableFunc(out, func(a, b migrationRuntime) int {
		if a.Job != b.Job {
			if a.Job == stopping {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Instance, b.Instance)
	})
	return out
}

// migrationBundleHome reads from the manifest where ctl manages an instance.
// A host instance without a dir is installed below the root its bundle was
// built with, which the inventory does not say.
func migrationBundleHome(r engine.Renderer, item target.Target, secrets string) (dir, stop string) {
	if secrets == "" {
		return "", ""
	}
	files, err := r.RenderAll([]string{item.Instance})
	if err != nil {
		return "", ""
	}
	for _, f := range files {
		if f.Path != engine.ManifestPath(item.Node, item.Service, item.Instance) {
			continue
		}
		m, err := bundle.Parse(f.Bytes)
		if err != nil {
			return "", ""
		}
		if m.Container != nil {
			return m.Container.Dir, "uninstall"
		}
		return cmp.Or(m.Dir, "BUNDLE_DIR/"+m.Service), "stop"
	}
	return "", ""
}

// writeBundleMoves writes one command block per instance that ctl manages.
// Its whole directory moves: data in mnt/, and ctl and its records beside it.
func writeBundleMoves(b *bytes.Buffer, runs []migrationRuntime, intro string, commands func(migrationRuntime) string) {
	first := true
	for _, run := range runs {
		if run.Dir == "" {
			continue
		}
		if first {
			b.WriteString("\n" + intro + "\n")
			first = false
		}
		fmt.Fprintf(b, "\n%s%s\n\n```sh\n%s```\n", migrationRunLabel(run), migrationJobLabel(run), commands(run))
	}
}

func migrationBundleArchive(run migrationRuntime) string {
	return `"$M/data/` + strings.ReplaceAll(run.Instance, "/", "-") + `.tgz"`
}

func (r *migrationReport) writeProcedure(b *bytes.Buffer, attention []migrationAttentionItem) {
	p := r.Procedure
	replace := p.Scenario == Replace
	r.writeProcedureIntro(b, replace)
	r.writeStopPhase(b, replace)
	r.writeBackupPhase(b, replace)
	r.writeManualPhase(b, attention, replace)
	r.writeImportPhase(b, replace)
	r.writeStartPhase(b)
	r.writeVerifyPhase(b)
	writeRollback(b, replace)
}

func migrationRunLabel(run migrationRuntime) string {
	return mdCode(run.Service + "/" + inventory.LocalName(run.Instance))
}

func (r *migrationReport) writeProcedureIntro(b *bytes.Buffer, replace bool) {
	p := r.Procedure
	b.WriteString("\nBefore removing containers, record all live mounts and volume names. An instance that `ctl` manages moves as its whole directory, hidden files and permissions included. Verify the copy and back up external storage separately. Anonymous volumes may remain on disk without being reattached.\n")
	if replace {
		b.WriteString("\n**Scenario: replace with a new machine.** The new host starts empty; data travels as an archive and phase 4 imports it.\n")
		b.WriteString("\nCommands run on the **workstation** holding the generator root, the **old host** and the **new host**.")
	} else {
		b.WriteString("\n**Scenario: relocate this machine.** The same hardware moves; Docker volumes and bind paths stay on its disks, so phase 4 has nothing to import. The archive from phase 2 is the rollback.\n")
		b.WriteString("\nCommands run on the **workstation** holding the generator root and on the **host**, before and after the move.")
	}
	b.WriteString(" `$M` is the working directory on the hosts:\n\n```sh\nM=~/rhumb-migration\n```\n")
	fmt.Fprintf(b, "\nInventory addresses — before: %s; after: %s.\n", migrationInline(p.OldAddresses), migrationInline(p.NewAddresses))
}

// writeStopPhase is phase 1: take services offline on the old host.
func (r *migrationReport) writeStopPhase(b *bytes.Buffer, replace bool) {
	p := r.Procedure
	b.WriteString("\n### Phase 1 — Take services offline (old host)\n\nOn the workstation, check the inventory and export what the old host runs from:\n\n```sh\n")
	fmt.Fprintf(b, "rhumb check\nrhumb export node:%s --to %s --yes\nssh OLD_HOST 'mkdir -p ~/rhumb-migration/old'\nrsync -a %s/ OLD_HOST:rhumb-migration/old/\n```\n\nDo this before applying the plan: once applied, the inventory no longer has the old node to export. A rollback builds from it. Keep the trailing `/` on the rsync source, or the export lands one directory too deep.\n", shellQuote(r.OldID), shellQuote(p.OldBundle), shellQuote(p.OldBundle))
	b.WriteString("\nOn the old host, record what runs and where each container's data lives, before anything removes a container:\n\n```sh\nmkdir -p \"$M/data\"\ndocker ps --format '{{.Names}}\\t{{.Status}}' > \"$M/data/docker-ps.txt\"\n")
	fmt.Fprintf(b, "docker ps -aq | xargs -r docker inspect -f %s > \"$M/data/mounts.txt\"\n```\n", migrationMountsFormat)
	writeBundleMoves(b, p.Old, "Stop each instance that `ctl` manages. Jobs stop before the services they read. Replace `BUNDLE_DIR` with where the bundles were unpacked: their node writes no directory.", func(run migrationRuntime) string {
		return fmt.Sprintf("(cd %s && sudo ./ctl %s)\n", shellQuote(run.Dir), run.Stop)
	})
	if len(p.Old) == 0 {
		b.WriteString("\nNo managed runtime instance runs on this node.\n")
	}
	b.WriteString("\n")
	writeUnknownHomes(b, p.Old, "Stop")
	b.WriteString("- [ ] `docker ps` lists none of the stopped containers.\n- [ ] Compare each source in `$M/data/mounts.txt` with the directories above. Phase 2 archives those directories only; a named volume, a bind mount elsewhere or a deploy key under `~/.ssh` is not in them; ")
	if replace {
		b.WriteString("copy it to the new host yourself, or the new host starts without it.\n")
	} else {
		b.WriteString("it stays where it is on this machine, so a copy is only a safeguard against a damaged disk.\n")
	}
}

// writeUnknownHomes lists the instances whose directory the report cannot
// name: without a secrets root, or when its render fails, there is no
// manifest.
func writeUnknownHomes(b *bytes.Buffer, runs []migrationRuntime, verb string) {
	for _, run := range runs {
		if run.Dir == "" {
			fmt.Fprintf(b, "- [ ] %s: its manifest was not rendered, so its directory is unknown. %s it with its `ctl`, or with its own service manager if it has none.\n", migrationRunLabel(run), verb)
		}
	}
}

// writeBackupPhase is phase 2: back up data on the old host.
func (r *migrationReport) writeBackupPhase(b *bytes.Buffer, replace bool) {
	p := r.Procedure
	b.WriteString("\n### Phase 2 — Back up data (old host)\n")
	if replace {
		b.WriteString("\nA bind mount of large shared storage (media, home directories) can be left out when the new host mounts the same storage.\n")
	} else {
		b.WriteString("\nNothing here is deleted; this archive is what you restore from if the move damages a disk.\n")
	}
	b.WriteString("\nStop and back up any volume outside the directories below manually. Anonymous volumes will not automatically reattach after container removal. Check sizes first:\n\n```sh\ncut -d'|' -f3 \"$M/data/mounts.txt\" | sort -u | sudo xargs -r du -sh\n```\n")
	writeBundleMoves(b, p.Old, "Archive the whole directory of each instance that `ctl` manages. `ctl`, its records and `mnt/` belong together.", func(run migrationRuntime) string {
		return fmt.Sprintf("sudo tar -C %s -czpf %s .\n", shellQuote(run.Dir), migrationBundleArchive(run))
	})
	b.WriteString("\nPack it, then copy the archive off this machine:\n\n```sh\nsudo tar -C ~ -czpf ~/rhumb-migration-data.tgz rhumb-migration/data\nsha256sum ~/rhumb-migration-data.tgz\n```\n")
}

// writeManualPhase is phase 3: the manual work between the hosts.
func (r *migrationReport) writeManualPhase(b *bytes.Buffer, attention []migrationAttentionItem, replace bool) {
	p := r.Procedure
	b.WriteString("\n### Phase 3 — Manual work\n\n")
	if len(attention) != 0 {
		b.WriteString("- [ ] Resolve each item in [Needs attention](#2.%20Needs%20attention):\n")
		for i, item := range attention {
			fmt.Fprintf(b, "  - [ ] 2.%d %s\n", i+1, item.title)
		}
	}
	if replace {
		b.WriteString("- [ ] Bring up the new machine: install Docker, and create the external networks, mounts and directories the old host had. `$M/data/mounts.txt` records what the old containers used.\n- [ ] Configure its interfaces so `ip -brief address` shows:\n")
	} else {
		b.WriteString("- [ ] Shut the machine down, move it and boot it. Configure its interfaces so `ip -brief address` shows:\n")
	}
	for _, address := range p.NewAddresses {
		fmt.Fprintf(b, "  - %s\n", mdCode(address))
	}
	fmt.Fprintf(b, "- [ ] On the workstation, apply the inventory change: run the plan with `rhumb migrate node ... --apply`, or apply it from a front end. Then check it and export the new bundle:\n\n  ```sh\n  rhumb check\n  rhumb export node:%s --to %s --yes\n  ssh NEW_HOST 'mkdir -p ~/rhumb-migration/new'\n  rsync -a %s/ NEW_HOST:rhumb-migration/new/\n  ```\n\n",
		shellQuote(r.NewID), shellQuote(p.NewBundle), shellQuote(p.NewBundle))
	b.WriteString("  Keep the `.rhumb-migration-backup-*` path the apply result prints; it is the inventory rollback.\n")
	if replace {
		b.WriteString("- [ ] Copy `~/rhumb-migration-data.tgz` to the new host, compare its `sha256sum`, and unpack it: `tar -C ~ -xzpf ~/rhumb-migration-data.tgz`.\n")
	}
	b.WriteString("- [ ] Review each `manifest.yaml` and configuration file in the new bundle before running anything.\n")
}

// writeImportPhase is phase 4: import data on the new host.
func (r *migrationReport) writeImportPhase(b *bytes.Buffer, replace bool) {
	p := r.Procedure
	b.WriteString("\n### Phase 4 — Import data (new host)\n\n")
	imports := 0
	if replace {
		writeBundleMoves(b, p.New, "Unpack each directory that `ctl` manages into the path the new inventory gives it. Create the user that owns `mnt/` first, with the same numeric ID. Restore a volume kept outside it by hand.", func(run migrationRuntime) string {
			old := migrationOldRuntime(p, run.Instance)
			if old == nil || old.Dir == "" {
				return "# a new instance: nothing to import\n"
			}
			imports++
			return fmt.Sprintf("sudo mkdir -p %s\nsudo tar -C %s -xzpf %s\n", shellQuote(run.Dir), shellQuote(run.Dir), migrationBundleArchive(*old))
		})
	}
	if !replace {
		b.WriteString("Nothing to import: the data is still on this machine. Confirm the volumes survived the move:\n\n```sh\ndocker volume ls\n```\n")
	} else if imports == 0 {
		b.WriteString("\nNo instance directory to import.\n")
	}
}

// writeStartPhase is phase 5: start services on the new host.
func (r *migrationReport) writeStartPhase(b *bytes.Buffer) {
	p := r.Procedure
	b.WriteString("\n### Phase 5 — Start services (new host)\n\nListening services start before the jobs that read them.\n")
	writeBundleMoves(b, p.New, "Build the new bundle of each instance that `ctl` manages with the deploy options it uses, then install it over the directory. Its records let the new `ctl` take over.", func(run migrationRuntime) string {
		return fmt.Sprintf("rhumb deploy build \"$M/new/%s\" --to \"$M/bundle/%s\"\nsudo \"$M/bundle/%s/ctl\" install\n", run.Export, run.Instance, run.Instance)
	})
	b.WriteString("\n")
	writeUnknownHomes(b, p.New, "Install")
	r.writeOtherTargets(b)
}

// writeVerifyPhase is phase 6: verify the new host.
func (r *migrationReport) writeVerifyPhase(b *bytes.Buffer) {
	p := r.Procedure
	b.WriteString("\n### Phase 6 — Verify\n\nOn the new host:\n\n")
	for _, run := range p.New {
		fmt.Fprintf(b, "- [ ] %s runs: `./ctl status`, `./ctl logs`\n", migrationRunLabel(run))
	}
	if len(p.Probe) != 0 {
		b.WriteString("\nFrom a client on each network, every address a route dials answers:\n\n| Network | Command | Instance | Route |\n|---|---|---|---|\n")
		for _, probe := range p.Probe {
			network := probe.Network
			if network == "" {
				network = "loopback, on the host"
			}
			fmt.Fprintf(b, "| %s | `nc -vz %s %d` | %s | %s |\n", network, probe.Address, probe.Port, mdCode(probe.Instance), mdCode(probe.Route))
		}
	}
	if len(r.DNS) != 0 {
		b.WriteString("\nDNS, from the networks clients use; section 2 names the expected ingress:\n\n")
		for _, item := range r.DNS {
			fmt.Fprintf(b, "- [ ] `dig +short %s`\n", item.Name)
		}
	}
	b.WriteString("\n- [ ] Each job ran once and wrote what it should; check its logs.\n- [ ] Data is complete: log in, open recent items, compare counts with `$M/data/docker-ps.txt` and what you remember of the old host.\n- [ ] `rhumb check` reports nothing unexpected.\n")
}

func writeRollback(b *bytes.Buffer, replace bool) {
	b.WriteString("\n### Rollback\n\n1. Stop the new services with their `ctl`.\n2. Restore the inventory from the `.rhumb-migration-backup-*` directory the apply result printed.\n")
	if replace {
		b.WriteString("3. Bring the old machine back; its disks were not touched.\n4. Start each instance again with the `ctl` still in its directory: `install` for a container, `start` for any other.\n")
	} else {
		b.WriteString("3. Restore the old network settings.\n4. Build each old bundle from the export in `$M/old` with `rhumb deploy build` and run its `ctl install`; if a disk was damaged, import `~/rhumb-migration-data.tgz` first as in the replace procedure.\n")
	}
	b.WriteString("5. Revert any DNS change you made.\n\nRemove `~/rhumb-migration`, the data archive and retained old secret paths only once rollback is no longer needed.\n")
}

func (r *migrationReport) writeOtherTargets(b *bytes.Buffer) {
	var lines []string
	for _, item := range r.Work {
		owner := item.Target.Node
		if owner == "" {
			owner = item.Target.User
		}
		if owner == r.OldID || owner == r.NewID {
			continue
		}
		label := mdCode(item.Target.Service + "/" + item.Target.Instance)
		bundle := "migration-other-" + owner
		var line string
		switch {
		case !item.Present:
			line = fmt.Sprintf("- [ ] %s on %s: retire the old output once its replacement works.", label, mdCode(owner))
		case item.Target.Export != "":
			line = fmt.Sprintf("- [ ] %s: `rhumb export instance:%s --to %s --yes`, then hand the files to %s.", label, shellQuote(item.Target.Instance), shellQuote(bundle), mdCode(owner))
		default:
			line = fmt.Sprintf("- [ ] %s on %s: `rhumb export instance:%s --to %s --yes`, build its bundle, copy it there and run `ctl install`.", label, mdCode(owner), shellQuote(item.Target.Instance), shellQuote(bundle))
		}
		if item.Unknown {
			line += " Render not compared: inspect it first."
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return
	}
	b.WriteString("\nOther machines whose files change — once the new host works:\n\n" + strings.Join(lines, "\n") + "\n")
}

func migrationOldRuntime(p migrationProcedure, newInstance string) *migrationRuntime {
	for i := range p.Old {
		if p.Pair[p.Old[i].Instance] == newInstance {
			return &p.Old[i]
		}
	}
	return nil
}

func migrationJobLabel(run migrationRuntime) string {
	if run.Job {
		return " (job)"
	}
	return ""
}

func migrationInline(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return mdCode(strings.Join(values, ", "))
}

func migrationListenerless(l engine.Loaded, nodeID, instanceID string) bool {
	inst, node, ok := l.Resolved.Program(instanceID, resolve.IncludeBroken)
	return ok && node.ID == nodeID && len(inst.Ports) == 0
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
