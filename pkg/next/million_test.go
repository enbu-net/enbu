//go:build scale

package next

import "testing"

func TestMillionFileIndex(t *testing.T) { t.Parallel(); inspectIndex(t, 1_000_000) }
