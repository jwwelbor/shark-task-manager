package runner

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

func bugSourceInventory(root, runtimeProject string, git func(...string) ([]byte, error)) (string, error) {
	h := sha256.New()
	field := func(data []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(data)))
		// hash.Hash.Write is documented never to return an error.
		_, _ = h.Write(n[:])
		_, _ = h.Write(data)
	}
	prefix, err := reviewRuntimePrefix(runtimeProject)
	if err != nil {
		return "", err
	}
	status, err := cleanReviewStatus(runtimeProject, git)
	if err != nil {
		return "", err
	}
	field(status)
	for _, args := range [][]string{{"diff", "--no-ext-diff", "--binary"}, {"diff", "--no-ext-diff", "--cached", "--binary"}} {
		out, err := git(args...)
		if err != nil {
			return "", err
		}
		field(out)
	}
	names, err := git("ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	worktrees, err := reviewWorktreePrefixes(root, runtimeProject, git)
	if err != nil {
		return "", err
	}
	if err := hashUntrackedInventory(root, prefix, worktrees, names, field); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashUntrackedInventory(root, prefix string, worktrees []string, names []byte, field func([]byte)) error {
	confined, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	// Closing a read-only directory handle cannot affect inventory integrity.
	defer func() { _ = confined.Close() }()
	for _, name := range bytes.Split(names, []byte{0}) {
		if len(name) == 0 || reviewRuntimeUntracked(string(name), prefix, worktrees) {
			continue
		}
		field(name)
		kind, content, err := bugSourceInventoryEntry(confined, string(name))
		if err != nil {
			return err
		}
		field([]byte(kind))
		field(content)
	}
	return nil
}

func bugSourceInventoryEntry(root *os.Root, name string) (string, []byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return "", nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return bugInventoryLink(root, name, info)
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("unsupported untracked file type")
	}
	file, err := bugOpenVerifiedInventoryFile(root, name, info)
	if err != nil {
		return "", nil, err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(hash, file)
	closeErr := file.Close()
	if copyErr != nil {
		return "", nil, copyErr
	}
	if closeErr != nil {
		return "", nil, closeErr
	}
	return "file", hash.Sum(nil), nil
}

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
