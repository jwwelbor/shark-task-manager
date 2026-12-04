package fileops

// RenameExclusive moves a path without replacing an existing destination.
// If the platform cannot provide that guarantee, it returns
// ErrRenameUnsupported.
func RenameExclusive(from, to string) error {
	return renameNoReplace(from, to)
}
