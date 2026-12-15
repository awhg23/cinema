package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatesAndKeepsBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cinema.log")
	w, err := NewRotatingWriter(path, 64<<10, 2)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}

	line := strings.Repeat("x", 1024) + "\n"
	for i := 0; i < 200; i++ { // ~200 KiB -> several rotations
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	for _, name := range []string{"cinema.log", "cinema.log.1", "cinema.log.2"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s missing: %v", name, err)
		}
		if info.Size() > 64<<10 {
			t.Fatalf("%s grew past the limit: %d", name, info.Size())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "cinema.log.3")); !os.IsNotExist(err) {
		t.Fatalf("unexpected third backup (err=%v)", err)
	}
}

func TestReopenAppendsToExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cinema.log")
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := NewRotatingWriter(path, 64<<10, 3)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	if _, err := w.Write([]byte("next\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	w.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "existing\nnext\n" {
		t.Fatalf("unexpected content: %q", data)
	}
}

func TestZeroBackupsTruncates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cinema.log")
	w, err := NewRotatingWriter(path, 64<<10, 0)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	for i := 0; i < 100; i++ {
		if _, err := w.Write([]byte(fmt.Sprintf("%01000d\n", i))); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatal("backups should be disabled")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 64<<10 {
		t.Fatalf("file exceeded limit: %d", info.Size())
	}
}
