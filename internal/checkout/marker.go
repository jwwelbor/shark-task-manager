package checkout

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/projectdocs"
)

const markerBytes = 16

func ensureMarker(admin *os.Root) (string, error) {
	marker, err := readMarker(admin)
	if err == nil {
		return marker, syncMarkerDirectory(admin)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var raw [markerBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("create checkout marker: %w", err)
	}
	marker = hex.EncodeToString(raw[:])
	if err := publishMarker(admin, marker); err != nil && !errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("publish checkout marker: %w", err)
	}
	marker, err = readMarker(admin)
	if err != nil {
		return "", err
	}
	return marker, syncMarkerDirectory(admin)
}

func readMarker(admin *os.Root) (string, error) {
	data, err := projectdocs.ReadBoundedRoot(admin, markerName, markerBytes*2+1)
	if err != nil {
		return "", fmt.Errorf("read checkout marker: %w", err)
	}
	marker := strings.TrimSpace(string(data))
	if _, err := hex.DecodeString(marker); err != nil || len(marker) != markerBytes*2 {
		return "", fmt.Errorf("invalid checkout registration marker")
	}
	return marker, nil
}

func publishMarker(admin *os.Root, marker string) error {
	staged := "." + markerName + "-" + marker
	file, err := admin.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Remove(staged) }()
	if err := writeMarker(file, marker); err != nil {
		return err
	}
	// The published name is visible only after all bytes are staged.
	return admin.Link(staged, markerName)
}

func writeMarker(file *os.File, marker string) (err error) {
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err := file.WriteString(marker + "\n"); err != nil {
		return err
	}
	return file.Sync()
}
