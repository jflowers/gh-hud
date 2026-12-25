// Package atomicfile writes state files so a crash never leaves one half
// written: the data goes to a temp file beside the target, which is then
// renamed over it.
package atomicfile

import "os"

// Mode is the permission a state file is written with.
const Mode os.FileMode = 0o600

// Write writes data to path through path+".tmp" and a rename. A reader
// sees either the old file or the new one, never a partial write.
func Write(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, Mode); err != nil { //nolint:gosec // G703: callers pass a path they built in their state dir
		return err
	}
	return os.Rename(tmp, path)
}
