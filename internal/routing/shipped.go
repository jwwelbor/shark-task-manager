package routing

import "github.com/jwwelbor/shark-task-manager/internal/modelclass"

// shippedClassRoutes holds the Claude-only default route lists per class
// (REQ-F-002, R-2026-12-28-03 D1/1A).
var shippedClassRoutes = map[string][]Route{
	modelclass.Deep:     {{Launcher: LauncherClaude, Model: "opus"}},
	modelclass.Balanced: {{Launcher: LauncherClaude, Model: "sonnet"}},
	modelclass.Fast:     {{Launcher: LauncherClaude, Model: "haiku"}},
}

// ShippedClassRoutes returns a defensive copy of the shipped default route list
// for class, or nil when class is unknown (REQ-F-002).
func ShippedClassRoutes(class string) []Route {
	src, ok := shippedClassRoutes[class]
	if !ok {
		return nil
	}
	out := make([]Route, len(src))
	copy(out, src)
	return out
}

// ShippedClasses returns a deep copy of all shipped class route lists (REQ-F-002).
func ShippedClasses() map[string][]Route {
	out := make(map[string][]Route, len(shippedClassRoutes))
	for k, v := range shippedClassRoutes {
		cp := make([]Route, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}
