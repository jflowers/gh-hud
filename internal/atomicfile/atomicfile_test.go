package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWrite(t *testing.T) {
	t.Run("new file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "state.json")
		if err := Write(path, []byte(`{"a":1}`)); err != nil {
			t.Fatalf("Write: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != `{"a":1}` {
			t.Errorf("content = %q, want %q", got, `{"a":1}`)
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", st.Mode().Perm())
		}
		if _, err := os.Stat(path + ".tmp"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("temp file left behind: %v", err)
		}
	})

	t.Run("replaces existing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "state.json")
		if err := os.WriteFile(path, []byte("old content that is longer"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Write(path, []byte("new")); err != nil {
			t.Fatalf("Write: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "new" {
			t.Errorf("content = %q, want %q", got, "new")
		}
	})

	t.Run("goes through a rename", func(t *testing.T) {
		// A hard link to the old file keeps its inode. A write in place
		// would change what the link reads; a rename leaves it alone.
		dir := t.TempDir()
		path := filepath.Join(dir, "state.json")
		link := filepath.Join(dir, "link")
		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(path, link); err != nil {
			t.Skipf("hard links unsupported: %v", err)
		}
		if err := Write(path, []byte("new")); err != nil {
			t.Fatalf("Write: %v", err)
		}
		got, err := os.ReadFile(link)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "old" {
			t.Errorf("old inode reads %q, want %q: file was written in place", got, "old")
		}
	})

	t.Run("temp write fails", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing", "state.json")
		err := Write(path, []byte("x"))
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("err = %v, want ErrNotExist", err)
		}
	})

	t.Run("rename fails", func(t *testing.T) {
		// The target is a non-empty directory: the temp write succeeds
		// and the rename over it fails.
		path := filepath.Join(t.TempDir(), "state.json")
		if err := os.MkdirAll(filepath.Join(path, "child"), 0o700); err != nil {
			t.Fatal(err)
		}
		err := Write(path, []byte("x"))
		var le *os.LinkError
		if !errors.As(err, &le) || le.Op != "rename" {
			t.Fatalf("err = %v, want a rename *os.LinkError", err)
		}
	})
}
