//go:build !unix

package hookcli

import (
	"errors"
	"os"
)

// tryLock: there is no flock here, so no child may save a position.
func tryLock(*os.File) error { return errors.ErrUnsupported }
