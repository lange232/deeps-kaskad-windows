/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2021 WireGuard LLC. All Rights Reserved.
 */

package services

import (
	"errors"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

// TunnelServiceNamePrefix names the per-tunnel services owned by the client.
const TunnelServiceNamePrefix = "DEEPSKASKADTunnel$"

func ServiceNameOfTunnel(tunnelName string) (string, error) {
	if !conf.TunnelNameIsValid(tunnelName) {
		return "", errors.New("Tunnel name is not valid")
	}
	return TunnelServiceNamePrefix + tunnelName, nil
}

func PipePathOfTunnel(tunnelName string) (string, error) {
	if !conf.TunnelNameIsValid(tunnelName) {
		return "", errors.New("Tunnel name is not valid")
	}
	return `\\.\pipe\ProtectedPrefix\Administrators\DEEPSKASKAD\` + tunnelName, nil
}
