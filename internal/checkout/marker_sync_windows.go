package checkout

import "os"

// Windows has no documented non-administrative directory-flush contract for
// this read-only handle. Preserve binding functionality without claiming that
// the published directory entry survives sudden power loss.
func syncMarkerDirectory(_ *os.Root) error { return nil }
