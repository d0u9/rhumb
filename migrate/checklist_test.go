package migrate

import (
	"bytes"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/engine"
)

func procedureText(t *testing.T, node, scenario string, withSecrets bool) string {
	t.Helper()
	root, secrets := examplesRoot(t)
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !withSecrets {
		secrets = ""
	}
	rep := &migrationReport{OldID: node, NewID: node}
	rep.Procedure = buildMigrationProcedure(l, l, node, node, root, secrets, scenario, nil)
	var out bytes.Buffer
	rep.writeProcedure(&out, nil)
	return out.String()
}

func TestMigrationProcedureMovesWhatCtlManages(t *testing.T) {
	got := procedureText(t, "nas", Replace, true)
	at := 0
	for _, want := range []string{
		"docker inspect -f '{{$n := .Name}}",
		"(cd '/srv/docker/samba' && sudo ./ctl uninstall)",
		"sudo tar -C '/srv/docker/samba' -czpf \"$M/data/nas-samba-nas.tgz\" .",
		"sudo tar -C '/srv/docker/samba' -xzpf \"$M/data/nas-samba-nas.tgz\"",
		`rhumb deploy build "$M/new/files/samba/samba-nas" --to "$M/bundle/nas/samba-nas"`,
		`sudo "$M/bundle/nas/samba-nas/ctl" install`,
		"runs: `./ctl status`",
	} {
		i := strings.Index(got[at:], want)
		if i < 0 {
			t.Fatalf("missing %q, or out of order, in procedure:\n%s", want, got)
		}
		at += i
	}
	if strings.Contains(got, "install.sh") || strings.Contains(got, "%!") {
		t.Fatalf("procedure names a script nothing renders, or is badly formatted:\n%s", got)
	}
}

func TestMigrationProcedureImportsOnlyWhenReplacing(t *testing.T) {
	got := procedureText(t, "nas", Relocate, true)
	if strings.Contains(got, "-xzpf") || !strings.Contains(got, "Nothing to import") || !strings.Contains(got, "**Scenario: relocate this machine.**") {
		t.Fatalf("relocation imports data:\n%s", got)
	}
}

func TestMigrationProcedureWithoutSecretsNamesEachInstance(t *testing.T) {
	got := procedureText(t, "nas", Relocate, false)
	for _, want := range []string{"directory is unknown. Stop it", "directory is unknown. Install it"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in procedure:\n%s", want, got)
		}
	}
}
