package runner

import (
	"fmt"
	"os"
)

// bugGitRunner runs one git command against a fixed repository.
type bugGitRunner func(...string) ([]byte, error)

// bugOpenVerifiedInventoryFile opens a regular file without following a final
// symlink and confirms the opened file is still the one that was listed.
func bugOpenVerifiedInventoryFile(root *os.Root, name string, original os.FileInfo) (*os.File, error) {
	file, err := root.OpenFile(name, os.O_RDONLY|bugInventoryOpenFlags, 0)
	if err != nil {
		return nil, err
	}
	opened, statErr := file.Stat()
	if statErr != nil || !opened.Mode().IsRegular() || !os.SameFile(original, opened) {
		_ = file.Close() // Read-only close does not affect the rejected entry.
		return nil, fmt.Errorf("untracked file changed while opening")
	}
	current, err := root.Lstat(name)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(original, current) {
		_ = file.Close() // Read-only close does not affect the rejected entry.
		return nil, fmt.Errorf("untracked file changed while opening")
	}
	return file, nil
}

// bugInventoryLink reads a symlink target and confirms it did not change.
func bugInventoryLink(root *os.Root, name string, original os.FileInfo) (string, []byte, error) {
	target, err := root.Readlink(name)
	if err != nil {
		return "", nil, err
	}
	current, err := root.Lstat(name)
	if err != nil || !os.SameFile(original, current) {
		return "", nil, fmt.Errorf("untracked link changed while reading")
	}
	return "link", []byte(target), nil
}
