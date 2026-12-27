package assertion

import (
	"runtime"
	"strings"
	"testing"
)

func TestSplittingALongPathIsLinear(t *testing.T) {
	path := strings.Repeat("a", 64<<10)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	parts := splitPath(path + "..b[0].")
	runtime.ReadMemStats(&after)
	if len(parts) != 2 || parts[0] != path || parts[1] != "b[0]" {
		t.Fatalf("%d parts", len(parts))
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
		t.Errorf("splitting %d bytes allocated %d", len(path), used)
	}
}
