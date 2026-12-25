//go:build !darwin

package clipboard

import "testing"

func lockFile(*testing.T, string) func() { return func() {} }
