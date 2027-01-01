//go:build !linux && !darwin

package runnercli

import "errors"

func keeperPeerPID(int) (int, error) { return 0, errors.New("unsupported keeper manager") }

func keeperManager() string { return "unsupported" }
