//go:build !darwin || !cgo

package modelcache

import "errors"

func compile(string) (string, error) { return "", errors.ErrUnsupported }
