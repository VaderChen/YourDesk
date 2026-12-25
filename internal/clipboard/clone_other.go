//go:build !darwin

package clipboard

import (
	"errors"
	"os"
)

func cloneFile(*os.File) (*os.File, error) { return nil, errors.ErrUnsupported }
