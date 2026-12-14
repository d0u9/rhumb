package deploy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBundlePublicationRecoversInterruptedReplacement(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	stage, err := newStage(dst)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(stage.work, "previous"), 0700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(stage.work, "previous", "ctl"), []byte("old"), 0600)
	writeGoldenInput(t, filepath.Join(dst, "ctl"), []byte("new"), 0600)
	writeGoldenInput(t, filepath.Join(stage.work, "publish.json"), []byte(`[{"Name":"ctl","Incoming":true}]`), 0600)
	if err := stage.lock.Close(); err != nil {
		t.Fatal(err)
	}
	retry, err := newStage(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer retry.close()
	if got := readString(t, filepath.Join(dst, "ctl")); got != "old" {
		t.Fatalf("recovered ctl: %q", got)
	}
}
