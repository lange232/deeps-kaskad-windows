package kaskad

import (
	"errors"

	"golang.org/x/sys/windows"
)

func routeUnavailable(err error) bool {
	return errors.Is(err, windows.WSAEHOSTUNREACH) || errors.Is(err, windows.WSAENETUNREACH) || errors.Is(err, windows.WSAEADDRNOTAVAIL)
}
