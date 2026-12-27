//go:build !windows && !(darwin && cgo)

package awake

// Hold 在這個平台不處理。
func Hold(string, bool) func() { return func() {} }
