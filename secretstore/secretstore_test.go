package secretstore_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/secretstore"
)

func testInventory() (*inventory.Root, map[string]confgen.Manifest) {
	inv := &inventory.Root{
		Nodes: []inventory.Node{
			{
				ID:       "srv",
				Networks: inventory.Networks{"internet": "203.0.113.10"},
				Instances: []inventory.Instance{
					{ID: "srv/ss-srv", Service: "ssserver", Ports: inventory.PortsOf(map[string]int{"main": 38250})},
				},
			},
			{ID: "laptop", Owner: "dana"},
		},
		Users: map[string]inventory.User{
			"dana": {Access: []string{"sea"}},
		},
		Routes:    map[string]inventory.Route{"sea": {Hops: []string{"srv/ss-srv:main"}}},
		Networks:  []string{"internet"},
		Universal: "internet",
	}
	manifests := map[string]confgen.Manifest{
		"ssserver": {
			Secret:   confgen.Secret{Kind: "base64", Bytes: 32},
			Auth:     confgen.AuthPerPrincipal,
			Exports:  []string{"ss-json"},
			Template: "t",
		},
		"ss-json": {Auth: confgen.AuthNone, Template: "t"},
	}
	return inv, manifests
}

func mustDerive(t *testing.T, inv *inventory.Root, manifests map[string]confgen.Manifest) *derive.Model {
	t.Helper()
	graph := resolve.Resolve(inv)
	m, err := derive.Derive(graph, manifests)
	if err != nil {
		t.Fatalf("Derive: %v", err)
	}
	return m
}

func TestSync_MissingAndGenerate(t *testing.T) {
	inv, manifests := testInventory()
	model := mustDerive(t, inv, manifests)
	implied := engine.ImpliedSecrets(model)

	root := t.TempDir()
	res, err := secretstore.Sync(root, implied)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res.Missing) != 1 || len(res.Orphaned) != 0 {
		t.Fatalf("Sync = %+v, want one missing, none orphaned", res)
	}

	graph := resolve.Resolve(inv)
	if err := engine.GenerateSecrets(root, res.Missing, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	full := filepath.Join(root, "srv", "ss-srv", "main", "dana", "default")
	data, err := os.ReadFile(full)
	if err != nil {
		t.Fatalf("reading generated secret: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("generated secret is empty")
	}

	for path, want := range map[string]fs.FileMode{full: 0o600, filepath.Dir(full): 0o700} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %04o, want %04o", path, got, want)
		}
	}

	wantErr := "secretstore: " + full + " already exists, refusing to overwrite"
	if err := engine.GenerateSecrets(root, res.Missing, graph, manifests); err == nil || err.Error() != wantErr {
		t.Fatalf("Generate error = %v, want %q", err, wantErr)
	}
	if got, err := os.ReadFile(full); err != nil || !bytes.Equal(data, got) {
		t.Fatalf("Generate changed the existing file, read error: %v", err)
	}

	// A second Sync now finds nothing missing and nothing orphaned.
	res2, err := secretstore.Sync(root, implied)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res2.Missing) != 0 || len(res2.Orphaned) != 0 {
		t.Fatalf("Sync = %+v, want none missing, none orphaned", res2)
	}
}

// TestSync_RenameProducesTheHint is the case that matters most: renaming a
// node produces one new implied path and leaves one orphaned file, and sync
// must say so rather than silently generating a new random value on one
// side of what was really one credential.
func TestSync_RenameProducesTheHint(t *testing.T) {
	inv, manifests := testInventory()
	model := mustDerive(t, inv, manifests)
	implied := engine.ImpliedSecrets(model)

	root := t.TempDir()
	graph := resolve.Resolve(inv)
	if err := engine.GenerateSecrets(root, implied, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	oldValue, err := os.ReadFile(filepath.Join(root, "srv", "ss-srv", "main", "dana", "default"))
	if err != nil {
		t.Fatal(err)
	}

	// Rename the credential in the inventory: default -> work. The old
	// secret file is still on disk under the old name.
	user := inv.Users["dana"]
	user.Credentials = map[string]inventory.Credential{"work": {Note: "the office laptop"}}
	inv.Users["dana"] = user
	inv.Nodes[1].Credential = "work"
	model2 := mustDerive(t, inv, manifests)
	implied2 := engine.ImpliedSecrets(model2)

	res, err := secretstore.Sync(root, implied2)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res.Missing) != 1 || len(res.Orphaned) != 1 {
		t.Fatalf("Sync = %+v, want exactly one missing and one orphaned", res)
	}
	if !res.RenameHint {
		t.Fatal("RenameHint = false, want true when counts match")
	}
	if res.Missing[0].Name != "work" || res.Orphaned[0].Name != "default" {
		t.Fatalf("Sync = %+v, want missing work and orphaned default", res)
	}

	// mv performs exactly that move, and a value carries over untouched.
	if err := secretstore.Mv(root, res.Orphaned[0].String(), res.Missing[0].String()); err != nil {
		t.Fatalf("Mv: %v", err)
	}
	res3, err := secretstore.Sync(root, implied2)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res3.Missing) != 0 || len(res3.Orphaned) != 0 {
		t.Fatalf("Sync after Mv = %+v, want none missing, none orphaned", res3)
	}
	newValue, err := os.ReadFile(filepath.Join(root, "srv", "ss-srv", "main", "dana", "work"))
	if err != nil {
		t.Fatal(err)
	}
	if string(newValue) != string(oldValue) {
		t.Fatal("Mv changed the secret's value")
	}
}

// TestSync_OwnGeneratedAndNotOrphaned pins the two directions a listed own
// secret must get right: Generate can create the file Sync reports missing,
// and once it exists Sync does not report it orphaned.
func TestSync_OwnGeneratedAndNotOrphaned(t *testing.T) {
	inv, manifests := testInventory()
	role := manifests["ssserver"]
	role.Self = confgen.SelfDecls{"psk": {}}
	manifests["ssserver"] = role
	model := mustDerive(t, inv, manifests)
	implied := engine.ImpliedSecrets(model)

	root := t.TempDir()
	res, err := secretstore.Sync(root, implied)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	foundMissing := false
	for _, p := range res.Missing {
		if p.Port == secretstore.SelfPort {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Fatalf("Sync.Missing = %+v, want ss-srv/self/psk among them", res.Missing)
	}

	graph := resolve.Resolve(inv)
	if err := engine.GenerateSecrets(root, res.Missing, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	res2, err := secretstore.Sync(root, implied)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res2.Missing) != 0 || len(res2.Orphaned) != 0 {
		t.Fatalf("Sync after Generate = %+v, want none missing, none orphaned", res2)
	}
}

// TestSync_OwnDroppedFromListIsOrphaned covers a name leaving a role's own
// list. The file stays on disk — Sync never deletes — and is reported, which
// is the whole point of the list being the single place own secrets are
// named: without it, a credential nothing generates any more is
// indistinguishable from one nothing ever generated.
func TestSync_OwnDroppedFromListIsOrphaned(t *testing.T) {
	inv, manifests := testInventory()
	role := manifests["ssserver"]
	role.Self = confgen.SelfDecls{"psk": {}}
	manifests["ssserver"] = role
	model := mustDerive(t, inv, manifests)
	implied := engine.ImpliedSecrets(model)

	root := t.TempDir()
	graph := resolve.Resolve(inv)
	if err := engine.GenerateSecrets(root, implied, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	role.Self = nil
	manifests["ssserver"] = role
	model2 := mustDerive(t, inv, manifests)
	implied2 := engine.ImpliedSecrets(model2)

	res, err := secretstore.Sync(root, implied2)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res.Orphaned) != 1 || res.Orphaned[0].String() != filepath.Join("srv", "ss-srv", "self", "psk") {
		t.Fatalf("Sync.Orphaned = %+v, want ss-srv/self/psk", res.Orphaned)
	}
	if _, err := os.Stat(filepath.Join(root, "srv", "ss-srv", "self", "psk")); err != nil {
		t.Fatalf("Sync deleted the orphaned file: %v", err)
	}
}

// TestSync_UnlistedOwnPathIsOrphaned covers an own/ file no role's own list
// accounts for. A template may still read it, and Sync will never regenerate
// it, so reporting it is what tells a reader either to list the name or to
// remove the file.
func TestSync_UnlistedOwnPathIsOrphaned(t *testing.T) {
	inv, manifests := testInventory()
	model := mustDerive(t, inv, manifests)
	implied := engine.ImpliedSecrets(model)

	root := t.TempDir()
	graph := resolve.Resolve(inv)
	if err := engine.GenerateSecrets(root, implied, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	ownPath := filepath.Join(root, "srv", "ss-srv", secretstore.SelfPort, "auth_password")
	if err := os.MkdirAll(filepath.Dir(ownPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ownPath, []byte("hunter2"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := secretstore.Sync(root, implied)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res.Orphaned) != 1 || res.Orphaned[0].String() != filepath.Join("srv", "ss-srv", "self", "auth_password") {
		t.Fatalf("Sync.Orphaned = %+v, want ss-srv/self/auth_password", res.Orphaned)
	}
}

func TestSync_PreviousFilesAreNeverOrphaned(t *testing.T) {
	inv, manifests := testInventory()
	model := mustDerive(t, inv, manifests)
	implied := engine.ImpliedSecrets(model)

	root := t.TempDir()
	graph := resolve.Resolve(inv)
	if err := engine.GenerateSecrets(root, implied, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	prev := filepath.Join(root, "srv", "ss-srv", "main", "dana", "default"+secretstore.PreviousSuffix)
	if err := os.WriteFile(prev, []byte("old-value"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := secretstore.Sync(root, implied)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res.Orphaned) != 0 {
		t.Fatalf("Sync = %+v, want a .previous file never reported orphaned", res)
	}
}

func TestReadPrevious(t *testing.T) {
	inv, manifests := testInventory()
	model := mustDerive(t, inv, manifests)
	implied := engine.ImpliedSecrets(model)
	p := implied[0]

	root := t.TempDir()
	graph := resolve.Resolve(inv)
	if err := engine.GenerateSecrets(root, implied, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	if _, ok, err := secretstore.ReadPrevious(root, p); err != nil || ok {
		t.Fatalf("ReadPrevious with no .previous file = %v, %v, want false, nil", ok, err)
	}

	if err := os.WriteFile(filepath.Join(root, p.String())+secretstore.PreviousSuffix, []byte("old-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	value, ok, err := secretstore.ReadPrevious(root, p)
	if err != nil {
		t.Fatalf("ReadPrevious: %v", err)
	}
	if !ok || value != "old-value" {
		t.Fatalf("ReadPrevious = %q, %v, want %q, true", value, ok, "old-value")
	}
}

func TestPreviousModTimes(t *testing.T) {
	inv, manifests := testInventory()
	model := mustDerive(t, inv, manifests)
	implied := engine.ImpliedSecrets(model)
	p := implied[0]

	root := t.TempDir()
	graph := resolve.Resolve(inv)
	if err := engine.GenerateSecrets(root, implied, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	previousPath := filepath.Join(root, p.String()) + secretstore.PreviousSuffix
	if err := os.WriteFile(previousPath, []byte("old-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-9 * 24 * time.Hour)
	if err := os.Chtimes(previousPath, stamp, stamp); err != nil {
		t.Fatal(err)
	}

	got, err := secretstore.PreviousModTimes(root)
	if err != nil {
		t.Fatalf("PreviousModTimes: %v", err)
	}
	mtime, ok := got[p.String()]
	if !ok {
		t.Fatalf("PreviousModTimes = %v, want an entry for %s", got, p)
	}
	if !mtime.Equal(stamp) {
		t.Fatalf("PreviousModTimes[%s] = %v, want %v", p, mtime, stamp)
	}
}

// TestSync_NonCredentialFilesAreNotOrphans covers the two things under a
// secrets root that are never credentials: a file beside the instance
// directories, and a dotfile anywhere. Reporting them would be noise nobody
// can act on, and `rhumb init` writes both.
func TestSync_NonCredentialFilesAreNotOrphans(t *testing.T) {
	inv, manifests := testInventory()
	model := mustDerive(t, inv, manifests)
	implied := engine.ImpliedSecrets(model)

	root := t.TempDir()
	graph := resolve.Resolve(inv)
	if err := engine.GenerateSecrets(root, implied, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	write := func(parts ...string) {
		t.Helper()
		p := filepath.Join(append([]string{root}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md")
	write(".gitignore")
	write("srv", "ss-srv", ".DS_Store")

	res, err := secretstore.Sync(root, implied)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res.Orphaned) != 0 {
		t.Fatalf("Orphaned = %+v, want none of them reported", res.Orphaned)
	}

	// A stray file deeper in is still a credential nothing implies.
	write("srv", "ss-srv", "main", "dana", "stray")
	res, err = secretstore.Sync(root, implied)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res.Orphaned) != 1 || res.Orphaned[0].Name != "stray" {
		t.Fatalf("Orphaned = %+v, want the stray credential reported", res.Orphaned)
	}
}

// TestReadSelf_MirrorsTheTree covers the render context's self datasource:
// a single value reads as a string, and a set or a record reads as a map,
// so self.psk.users is written the way its path is.
func TestReadSelf_MirrorsTheTree(t *testing.T) {
	root := t.TempDir()
	writeSecretFile(t, root, "srv/ss-srv/self/tls_key", "pem")
	writeSecretFile(t, root, "srv/ss-srv/self/psk/users", "a")
	writeSecretFile(t, root, "srv/ss-srv/self/account/main/uuid", "u")

	writeSecretFile(t, root, "srv/ss-srv/self/psk/.users.123.rhumb-part", "pending")

	self, err := secretstore.ReadSelf(root, "srv/ss-srv")
	if err != nil {
		t.Fatalf("ReadSelf: %v", err)
	}
	if self["tls_key"] != "pem" {
		t.Fatalf("tls_key = %v, want the string", self["tls_key"])
	}
	psk, ok := self["psk"].(map[string]any)
	if !ok || len(psk) != 1 || psk["users"] != "a" {
		t.Fatalf("psk = %#v, want a map holding users", self["psk"])
	}
	account, ok := self["account"].(map[string]any)
	if !ok {
		t.Fatalf("account = %#v, want a map of keys", self["account"])
	}
	main, ok := account["main"].(map[string]any)
	if !ok || main["uuid"] != "u" {
		t.Fatalf("account.main = %#v, want a map of fields", account["main"])
	}
}

// writeSecretFile writes one credential file under root, creating its
// directories, for a test constructing a tree by hand.
func writeSecretFile(t *testing.T, root, rel, value string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadersDropComments(t *testing.T) {
	root := t.TempDir()
	p := secretstore.Path{Instance: "node-1/ss-01", Port: "users", Group: "alice", Name: "default"}
	self := filepath.Join(root, "node-1/ss-01", secretstore.SelfPort, "web_password_hash")
	for path, content := range map[string]string{
		filepath.Join(root, p.String()):                              "current\n# note\n",
		filepath.Join(root, p.String()) + secretstore.PreviousSuffix: "old\n# note\n",
		self: "hash\n# note\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got, err := secretstore.ReadValue(root, p); err != nil || got != "current" {
		t.Errorf("ReadValue = %q, %v", got, err)
	}
	if got, ok, err := secretstore.ReadPrevious(root, p); err != nil || !ok || got != "old" {
		t.Errorf("ReadPrevious = %q, %v, %v", got, ok, err)
	}
	own, err := secretstore.ReadSelf(root, "node-1/ss-01")
	if err != nil || own["web_password_hash"] != "hash" {
		t.Errorf("ReadSelf = %v, %v", own, err)
	}
}

func TestSyncIgnoresPublishTemporaryFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "host-a", "example-server", "self")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(root, ".x.rhumb-part"), filepath.Join(dir, ".example-key.123.rhumb-part")} {
		if err := os.WriteFile(path, []byte("synthetic partial value"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := secretstore.Sync(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Orphaned) != 0 {
		t.Fatalf("temporary files reported as orphaned: %v", result.Orphaned)
	}
}

// Mv never replaces a file at the destination: it stops, removes the links
// it made and leaves both trees as they were.
func TestMv_RefusesAnExistingDestinationAndRollsBack(t *testing.T) {
	root := t.TempDir()
	for path, value := range map[string]string{
		"host-a/example/main/alice/default": "synthetic-alice",
		"host-a/example/main/bob/default":   "synthetic-bob",
		"host-b/example/main/bob/default":   "synthetic-existing",
	} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := secretstore.Mv(root, "host-a/example", "host-b/example"); err == nil {
		t.Fatal("Mv replaced an existing destination")
	}
	for path, want := range map[string]string{
		"host-a/example/main/alice/default": "synthetic-alice",
		"host-a/example/main/bob/default":   "synthetic-bob",
		"host-b/example/main/bob/default":   "synthetic-existing",
	} {
		if got, err := os.ReadFile(filepath.Join(root, path)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "host-b/example/main/alice/default")); !os.IsNotExist(err) {
		t.Errorf("a link made before the failure was left behind: %v", err)
	}
	for _, bad := range [][2]string{{"../outside", "host-b"}, {"host-a", "host-a/example/inside"}} {
		if err := secretstore.Mv(root, bad[0], bad[1]); err == nil {
			t.Errorf("Mv(%q, %q) succeeded", bad[0], bad[1])
		}
	}
}

func TestMvResumesAfterSourceRemovalFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires unprivileged directory permissions")
	}
	root := t.TempDir()
	for _, rel := range []string{"node-1/example-a/key", "node-1/example-b/key"} {
		writeSecretFile(t, root, rel, "synthetic")
	}
	blocked := filepath.Join(root, "node-1/example-b")
	if err := os.Chmod(blocked, 0o500); err != nil {
		t.Fatal(err)
	}
	err := secretstore.Mv(root, "node-1", "node-2")
	if restore := os.Chmod(blocked, 0o700); restore != nil {
		t.Fatal(restore)
	}
	if err == nil {
		t.Fatal("expected failure removing the second source file")
	}
	if err := secretstore.Mv(root, "node-1", "node-2"); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"node-2/example-a/key", "node-2/example-b/key"} {
		if data, err := os.ReadFile(filepath.Join(root, rel)); err != nil || string(data) != "synthetic" {
			t.Fatalf("%s: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "node-1")); !os.IsNotExist(err) {
		t.Fatalf("source remained: %v", err)
	}
}

func TestMvRefusesDestinationOutsideRootThroughSymlink(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeSecretFile(t, root, "node-1/example", "synthetic")
	if err := os.Symlink(outside, filepath.Join(root, "node-2")); err != nil {
		t.Fatal(err)
	}
	if err := secretstore.Mv(root, "node-1/example", "node-2/example"); err == nil {
		t.Fatal("move escaped secrets root")
	}
	if _, err := os.Stat(filepath.Join(outside, "example")); !os.IsNotExist(err) {
		t.Fatalf("outside destination: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "node-1/example")); err != nil {
		t.Fatal(err)
	}
}
