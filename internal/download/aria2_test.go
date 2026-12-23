package download

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPartDoneUsesSidecarWhenAria2ResumeFileExists(t *testing.T) {
	dir := t.TempDir()
	final := filepath.Join(dir, "ep.mkv")
	if err := os.WriteFile(partPath(final), make([]byte, 10), 0644); err != nil {
		t.Fatal(err)
	}
	if got := partDone(final, partInfo{Done: 100}); got != 10 {
		t.Fatalf("without control file: got %d, want 10", got)
	}
	if err := os.WriteFile(controlPath(final), nil, 0644); err != nil {
		t.Fatal(err)
	}
	// aria2's partial file has gaps, so its byte size says nothing.
	if got := partDone(final, partInfo{Done: 100}); got != 100 {
		t.Fatalf("with control file: got %d, want 100", got)
	}
}

func TestDeleteFilesRemovesPartSidecarAndControl(t *testing.T) {
	final := filepath.Join(t.TempDir(), "ep.mkv")
	for _, f := range []string{partPath(final), infoPath(final), controlPath(final)} {
		if err := os.WriteFile(f, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	deleteFiles(final)
	for _, f := range []string{partPath(final), infoPath(final), controlPath(final)} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s left behind", filepath.Base(f))
		}
	}
}
