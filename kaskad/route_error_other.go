//go:build !windows

package kaskad

import (
	"errors"
	"syscall"
)

func routeUnavailable(err error) bool {
	return errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EADDRNOTAVAIL)
}
