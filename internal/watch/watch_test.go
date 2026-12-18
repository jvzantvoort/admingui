package watch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func poll(t *testing.T, tl *Tailer) string {
	t.Helper()
	lines, err := tl.Poll()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "|")
}

func TestTailer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	tl := &Tailer{Path: path}
	if got := poll(t, tl); got != "" {
		t.Errorf("missing file: %q", got)
	}
	appendTo(t, path, "one\ntwo\r\nthr")
	if got := poll(t, tl); got != "one|two" {
		t.Errorf("got %q", got)
	}
	if got := poll(t, tl); got != "" {
		t.Errorf("no new data: %q", got)
	}
	appendTo(t, path, "ee\n\nfour\n")
	if got := poll(t, tl); got != "three||four" {
		t.Errorf("got %q", got)
	}
	appendTo(t, path, "tail")
	poll(t, tl)
	if s, ok := tl.Flush(); !ok || s != "tail" {
		t.Errorf("Flush = %q %v", s, ok)
	}
	if _, ok := tl.Flush(); ok {
		t.Error("second Flush returned data")
	}
}

func TestTailerTruncateAndReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	tl := &Tailer{Path: path}
	appendTo(t, path, "aaaaaaaa\nbbbbbbbb\n")
	poll(t, tl)

	if err := os.WriteFile(path, []byte("new\n"), 0o600); err != nil { // truncated, shorter
		t.Fatal(err)
	}
	if got := poll(t, tl); got != "new" {
		t.Errorf("after truncate: %q", got)
	}

	tmp := path + ".tmp" // replaced by rename, longer than before
	if err := os.WriteFile(tmp, []byte("replaced file\nwith more lines\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if got := poll(t, tl); got != "replaced file|with more lines" {
		t.Errorf("after replace: %q", got)
	}
}

func TestTailerSplitsLongLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	appendTo(t, path, strings.Repeat("x", MaxLineLength+10))
	tl := &Tailer{Path: path}
	lines, err := tl.Poll()
	if err != nil || len(lines) != 1 || len(lines[0]) != MaxLineLength {
		t.Fatalf("got %d lines, err %v", len(lines), err)
	}
	if s, _ := tl.Flush(); len(s) != 10 {
		t.Errorf("rest = %d bytes", len(s))
	}
}

func TestFileState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	var s FileState
	check := func(want bool) {
		t.Helper()
		got, err := s.Changed(path)
		if err != nil || got != want {
			t.Errorf("Changed = %v, %v; want %v", got, err, want)
		}
	}
	check(false) // missing
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(true)
	check(false)

	// Same size and, on coarse clocks, the same mtime: the rename changes the inode.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(tmp, time.Time{}, mustStat(t, path).ModTime())
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	check(true)

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(true)
	check(false)
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

func TestTailerMaxRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	appendTo(t, path, "aaaa\nbbbb\ncccc\n")
	tl := &Tailer{Path: path, MaxRead: 7}
	var got []string
	for range 5 {
		got = append(got, poll(t, tl))
	}
	if strings.Join(got, ";") != "aaaa;bbbb;cccc;;" {
		t.Errorf("got %q", got)
	}
}
