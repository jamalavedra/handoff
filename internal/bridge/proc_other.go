//go:build !unix

package bridge

import (
	"errors"
	"os"
	"os/exec"
)

// The server still builds here; the bridge runs on macOS and Linux only.
const supported = false

func group(*exec.Cmd)    {}
func endGroup(*exec.Cmd) {}

func lock(*os.File) (bool, error) { return false, errors.ErrUnsupported }
