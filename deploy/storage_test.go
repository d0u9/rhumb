package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

func TestStorageWarningsSeparateDependenciesFromData(t *testing.T) {
	m := bundle.Manifest{Container: &bundle.Container{
		Dir: "/srv/app", Volumes: map[string]string{"records": "/records"},
		Mounts: []bundle.Mount{
			{Source: "/srv/app/mnt/etc", Target: "/etc/app"},
			{Source: "/srv/app/mnt-other", Target: "/data"},
			{Source: "/shared/rules", Target: "/rules", ReadOnly: true},
			{Source: "/shared/media", Target: "/media", External: true},
		},
	}, Files: []bundle.File{{Place: "/shared/file"}, {Place: "/shared/page", External: true}}}
	got := strings.Join(StorageWarnings(m), "\n")
	for _, want := range []string{"Named volume: records -> container path /", "Writable external mount: host path /srv/app/mnt-other", "Read-only external dependency: host path /shared/rules", "External file: host path /shared/file"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "/mnt/etc") || strings.Contains(got, "/shared/media") || strings.Contains(got, "/shared/page") {
		t.Fatal(got)
	}
}

func TestRebuildPreservesUntrackedFilesAndRejectsUnsafeOwnership(t *testing.T) {
	src, dst := defined(t, writeExport(t), testDefs), t.TempDir()
	opt := Options{Platform: "darwin/arm64"}
	build := func() ([]BuildResult, error) { return BuildAll([]BuildTarget{{Source: src, Destination: dst}}, opt) }
	if _, err := build(); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(dst, "mnt", "var", "local")
	if err := os.MkdirAll(filepath.Dir(local), 0700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, local, []byte("keep"), 0600)
	link := filepath.Join(dst, "mnt", "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	result, err := build()
	if err != nil || len(result[0].Warnings) != 1 {
		t.Fatalf("link not reported: %v %v", result, err)
	}
	file := filepath.Join(dst, HostManagedFile)
	old := readString(t, file)
	for _, name := range []string{"mnt/var/local", "../outside", "mnt/link/file"} {
		writeGoldenInput(t, file, []byte(old+name+"\n"), 0600)
		if _, err := build(); err == nil {
			t.Errorf("accepted %s", name)
		}
		if readString(t, local) != "keep" {
			t.Fatal("lost untracked data")
		}
	}
}

func TestVolumeLifecycle(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	b := storageBundle(t, root, dir)
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(dockerRuns+`case "$1 $2" in
"image inspect") [ "$IMAGE" != unknown ] || exit 1; printf '%s\n' "$IMAGE" ;;
"pull "*) ;;
"container ls") echo srv.app ;;
"container inspect") printf '%s\n' "$LIVE" ;;
*) exit 1 ;;
esac
`), 0755)
	env := []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + bin + ":" + os.Getenv("PATH")}
	for _, tc := range []struct{ verb, image, live, want string }{
		{"install", "/data\n/cache", "", "/cache"},
		{"install", "unknown", "", "Cannot verify"},
		{"install", "/data/child", "", "/data/child"},
		{"start", "/cache", "", "/cache"},
		{"uninstall", "", "volume /volumes/random /records", "/records"},
		{"uninstall", "", "volume /volumes/random /records", "/records"},
	} {
		args := []string{tc.verb}
		if tc.verb != "uninstall" {
			args = append(args, "--accept-empty-data")
		}
		log, e := ctlRun(t, b, append(env, "IMAGE="+tc.image, "LIVE="+tc.live), args...)
		if e == nil || !strings.Contains(log, tc.want) || !strings.Contains(log, "--accept-external-storage") || exists(dir) || exists(filepath.Join(root, "calls")) {
			t.Fatalf("%s changed state or missed warning: %v %s", tc.verb, e, log)
		}
	}
	if log, e := ctlRun(t, b, append(env, "IMAGE=/data"), "install", "--accept-empty-data"); e != nil {
		t.Fatal(e, log)
	}
	for _, tc := range []struct{ verb, flag string }{{"install", "--yes"}, {"uninstall", "--accept-external-storage"}, {"uninstall", "-y"}} {
		if log, e := ctlRun(t, b, append(env, "IMAGE=/data", "LIVE=volume /volumes/random /records"), tc.verb, tc.flag); e != nil || !strings.Contains(log, "/records") {
			t.Fatal(tc, e, log)
		}
	}
	calls := strings.ReplaceAll(readString(t, filepath.Join(root, "calls")), "ps -a -q srv.app\n", "")
	if calls != "up -d\nup -d\ndown\ndown\n" {
		t.Fatal(calls)
	}
}

// An image already here is kept unless asked for; a missing one is pulled
// before storage is reviewed, so the review reads the image that runs.
func TestCtl_PullsMissingImagesAndNewerOnlyWhenAsked(t *testing.T) {
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(dockerRuns+`case "$1 $2" in
"image inspect") [ -n "$HAVE" ] || [ -f "$PULLS" ] ;;
"pull "*) echo "$2" >>"$PULLS" ;;
"container ls") ;;
esac
`), 0755)
	for _, tc := range []struct {
		name, have, verb, flag, want string
	}{
		{"missing image", "", "install", "", "example:1\n"},
		{"missing image on start", "", "start", "", "example:1\n"},
		{"present image kept", "yes", "install", "", ""},
		{"present image on start", "yes", "start", "", ""},
		{"present image kept with --yes", "yes", "install", "--yes", ""},
		{"present image pulled", "yes", "install", "--pull", "example:1\n"},
	} {
		root := t.TempDir()
		b := storageBundle(t, root, filepath.Join(root, "app"))
		pulls := filepath.Join(root, "pulls")
		env := []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + bin + ":" + os.Getenv("PATH"), "HAVE=" + tc.have, "PULLS=" + pulls}
		if tc.verb == "start" {
			// What install left.
			if log, err := ctlRun(t, b, append(env, "HAVE=yes"), "install", "--yes"); err != nil {
				t.Fatalf("%s: %v %s", tc.name, err, log)
			}
		}
		args := []string{tc.verb}
		if tc.flag != "--yes" {
			args = append(args, "--accept-external-storage")
		}
		if tc.flag != "" {
			args = append(args, tc.flag)
		}
		if log, err := ctlRun(t, b, env, args...); err != nil {
			t.Fatalf("%s: %v %s", tc.name, err, log)
		}
		got := ""
		if exists(pulls) {
			got = readString(t, pulls)
		}
		if got != tc.want {
			t.Errorf("%s: pulled %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A path the container keeps in memory needs no volume of the image, whatever
// options it is written with; any other one is still reported, by the side it is on.
func TestCtl_ImageVolumeInMemory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	b := storageBundle(t, root, dir, func(man string) string {
		return strings.Replace(man, "container:\n", "container:\n  privileges: {tmpfs: [\"/run/app/:size=1m\", /cache]}\n", 1)
	})
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(dockerRuns+`case "$1 $2" in
"image inspect") printf '%s\n' "$IMAGE" ;;
"container ls") ;;
esac
`), 0755)
	env := []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + bin + ":" + os.Getenv("PATH")}
	log, err := ctlRun(t, b, append(env, "IMAGE=/cache\n/run/app/child"), "install")
	want := "Anonymous image volume: container path /run/app/child is kept by the container runtime, outside host directory " + dir + "/mnt\n"
	if err == nil || !strings.Contains(log, want) || strings.Count(log, "Anonymous image volume") != 1 {
		t.Fatalf("want only %q: %v\n%s", want, err, log)
	}
	if log, err := ctlRun(t, b, append(env, "IMAGE=/cache\n/run/app"), "install"); err != nil || strings.Contains(log, "WARNING") {
		t.Fatalf("a path in memory warned: %v\n%s", err, log)
	}
}

func storageBundle(t *testing.T, root, dir string, edits ...func(string) string) string {
	t.Helper()
	src, b := t.TempDir(), filepath.Join(root, "bundle")
	man := strings.Replace(placedManifest(dir, []string{"mnt/etc/app"}), dir+"/data", dir+"/mnt/data", 1)
	for _, edit := range edits {
		man = edit(man)
	}
	writeGoldenInput(t, filepath.Join(src, "fa"), []byte("test"), 0600)
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(man), 0600)
	if err := Build(src, b, Options{}); err != nil {
		t.Fatal(err)
	}
	return b
}

// A bind marked external is there by design: the live check passes it and
// still reports any other mount outside mnt/.
func TestCtl_LiveCheckSkipsExternalBinds(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	b := storageBundle(t, root, dir, func(man string) string {
		return strings.Replace(man, "create: true}\n", "create: true}\n    - {source: /shared/media, target: /media, external: true}\n", 1)
	})
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(dockerRuns+`case "$1 $2" in
"image inspect") ;;
"container ls") echo srv.app ;;
"container inspect") printf '%s\n' "$LIVE" ;;
esac
`), 0755)
	env := []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + bin + ":" + os.Getenv("PATH")}
	if log, err := ctlRun(t, b, append(env, "LIVE=bind /shared/media /media"), "install", "--accept-empty-data"); err != nil || strings.Contains(log, "WARNING") {
		t.Fatalf("external bind warned: %v %s", err, log)
	}
	log, err := ctlRun(t, b, append(env, "LIVE=bind /shared/media /media\nbind /other /o\nbind /shared/media old /old"), "start")
	if err == nil || !strings.Contains(log, "mnt: host path /other -> container path /o\n") || !strings.Contains(log, "mnt: host path /shared/media old -> container path /old\n") || strings.Contains(log, "container path /media") {
		t.Fatalf("other bind not reported alone: %v %s", err, log)
	}
}

// Two files placed outside the instance: ctl names only the one that does not
// say it belongs there.
func TestCtl_ReportsOnlyUnmarkedExternalFiles(t *testing.T) {
	root := t.TempDir()
	src, dst := t.TempDir(), filepath.Join(root, "bundle")
	man := placedManifest(filepath.Join(root, "app"), []string{"/srv/www/marked", "/srv/www/plain"})
	man = strings.Replace(man, "place: /srv/www/marked", "external: true, place: /srv/www/marked", 1)
	for _, name := range []string{"fa", "fb"} {
		writeGoldenInput(t, filepath.Join(src, name), []byte("test"), 0600)
	}
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(man), 0600)
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	ctl := readString(t, filepath.Join(dst, "ctl"))
	if !strings.Contains(ctl, "External file: host path /srv/www/plain") || strings.Contains(ctl, "External file: host path /srv/www/marked") {
		t.Fatal("ctl does not report the unmarked file alone")
	}
}

// A service that reviewed its own compose file is not asked about it again,
// and the live check still reports every mount it did not list.
func TestCtl_ReviewedComposeStorage(t *testing.T) {
	const unread = "Custom Compose file: verify all storage manually"
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(dockerRuns+`case "$1 $2" in
"container inspect") printf '%s\n' "$LIVE" ;;
esac
`), 0755)
	const listed, shown = "bind /srv/www/news /www", "Existing bind mount outside host directory DIR/mnt: host path /srv/www/news -> container path /www\n"
	for _, tc := range []struct {
		name, declared, live string
		want                 []string
	}{
		{"not declared", "", "", []string{unread}},
		{"not declared, live mount", "", listed, []string{unread, shown}},
		{"empty", "  compose_storage: {external: []}\n", "", nil},
		{"empty, live mount", "  compose_storage: {external: []}\n", listed, []string{shown}},
		{"listed", "  compose_storage: {external: [/srv/www/news]}\n", listed, nil},
		{"below and beside a listed path", "  compose_storage: {external: [/srv/www/news]}\n", listed + "\nbind /srv/www/news/old /old\nbind /srv/www/newer /newer",
			[]string{"host path /srv/www/news/old -> container path /old\n", "host path /srv/www/newer -> container path /newer\n"}},
		{"a source that goes on after a space", "  compose_storage: {external: [/srv/www/news]}\n", "bind /srv/www/news old /old", []string{"host path /srv/www/news old -> container path /old\n"}},
		{"named volume", "  compose_storage: {external: [/srv/www/news]}\n", "volume /srv/www/news /data", []string{"Existing volume mount outside host directory DIR/mnt: container runtime's path /srv/www/news -> container path /data\n"}},
		{"in memory", "  compose_storage: {external: []}\n", "tmpfs  /cache", nil},
	} {
		root := t.TempDir()
		dir, src, dst := filepath.Join(root, "app"), t.TempDir(), filepath.Join(root, "bundle")
		writeGoldenInput(t, filepath.Join(src, "own.yaml"), []byte("services: {}\n"), 0600)
		writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte("schema: 1\nnode: home\ninstance: app-01\nservice: app\nruntime: docker\nfiles:\n  - {path: own.yaml, mode: \"0644\"}\ncontainer:\n  dir: "+dir+"\n  compose: own.yaml\n"+tc.declared), 0600)
		if err := Build(src, dst, Options{}); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		// An installed project with one container.
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{filepath.Join(dir, "compose.yaml"), filepath.Join(root, "container")} {
			writeGoldenInput(t, name, nil, 0600)
		}
		log, err := ctlRun(t, dst, []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + bin + ":" + os.Getenv("PATH"), "LIVE=" + tc.live}, "uninstall")
		if (err != nil) != (len(tc.want) > 0) || strings.Count(log, " mount outside host directory ")+strings.Count(log, unread) != len(tc.want) {
			t.Errorf("%s: %v\n%s", tc.name, err, log)
		}
		for _, want := range tc.want {
			want = strings.ReplaceAll(want, "DIR", dir)
			if !strings.Contains(log, want) {
				t.Errorf("%s: missing %q in\n%s", tc.name, want, log)
			}
		}
	}
}
