// SPDX-License-Identifier: MIT
// Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.

package manager

import (
	"encoding/gob"
	"errors"
	"io"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

// Each field is a separate gob value. A transport error ends the stream;
// an operation error is the final string in the reply and preserves framing.
type commandStream struct {
	service *ManagerService
	in      *gob.Decoder
	out     *gob.Encoder
}

func (s *ManagerService) ServeConn(reader io.Reader, writer io.Writer) {
	stream := commandStream{s, gob.NewDecoder(reader), gob.NewEncoder(writer)}
	for {
		var method MethodType
		if !stream.read(&method) || !stream.dispatch(method) {
			return
		}
	}
}

func (c *commandStream) read(fields ...any) bool {
	for _, field := range fields {
		if c.in.Decode(field) != nil {
			return false
		}
	}
	return true
}

func (c *commandStream) reply(err error, fields ...any) bool {
	for _, field := range fields {
		if c.out.Encode(field) != nil {
			return false
		}
	}
	return c.out.Encode(errToString(err)) == nil
}

func (c *commandStream) dispatch(method MethodType) bool {
	switch method {
	case StoredConfigMethodType, StateMethodType, PublicKeyMethodType, WaitForStopMethodType, DeleteMethodType:
		return c.namedTunnel(method)
	case StartMethodType, StopMethodType:
		var name, key string
		return c.read(&name, &key) && c.reply(c.service.setRunning(name, key, method == StartMethodType))
	case CreateMethodType, CreateWithoutOverwriteMethodType:
		return c.create(method == CreateMethodType)
	case SetAppExclusionsMethodType, SetAppSelectionMethodType, SetAppRoutingMethodType, ApplyAppRoutingMethodType:
		return c.apps(method)
	case SetAllowedIPsMethodType, SetAllowedIPsAndSubnetsMethodType, SetAllowedIPsAndLocalSubnetsMethodType:
		return c.routes(method)
	case SetSharedSubnetsMethodType:
		var name, key string
		var subnets []string
		return c.read(&name, &key, &subnets) && c.reply(c.service.setSharedSubnets(name, key, subnets))
	case ReplaceConfigMethodType, ReplaceConfigWithApprovalMethodType:
		return c.replace(method == ReplaceConfigWithApprovalMethodType)
	case TunnelsMethodType:
		tunnels, err := c.service.Tunnels()
		return c.reply(err, tunnels)
	case TestDriverSetupMethodType:
		return c.toggle(c.service.TestDriverSetup)
	case QuitMethodType:
		return c.toggle(c.service.Quit)
	// These two replies have never included an error string.
	case TunnelTrafficMethodType:
		return c.out.Encode(tunnelTraffic.snapshot()) == nil
	case GlobalStateMethodType:
		return c.out.Encode(c.service.GlobalState()) == nil
	default:
		return false
	}
}

func (c *commandStream) namedTunnel(method MethodType) bool {
	var name string
	if !c.read(&name) {
		return false
	}
	switch method {
	case StoredConfigMethodType:
		cfg, err := c.service.StoredConfig(name)
		if cfg == nil {
			cfg = &conf.Config{}
		}
		return c.reply(err, *cfg)
	case StateMethodType:
		state, err := c.service.State(name)
		return c.reply(err, state)
	case PublicKeyMethodType:
		if !conf.TunnelNameIsValid(name) {
			return c.reply(errors.New("invalid tunnel name"), "")
		}
		cfg, err := conf.LoadFromName(name)
		if err != nil {
			return c.reply(err, "")
		}
		return c.reply(nil, cfg.Interface.PrivateKey.Public().String())
	case WaitForStopMethodType:
		return c.reply(c.service.WaitForStop(name))
	case DeleteMethodType:
		return c.reply(c.service.Delete(name))
	default:
		return false
	}
}

func (c *commandStream) create(overwrite bool) bool {
	var cfg conf.Config
	if !c.read(&cfg) {
		return false
	}
	tunnel, err := c.service.Create(&cfg, overwrite)
	if tunnel == nil {
		tunnel = &Tunnel{}
	}
	return c.reply(err, tunnel)
}

func (c *commandStream) apps(method MethodType) bool {
	var name, key string
	var apps, off []string
	var vpnOnly, disabled bool
	if !c.read(&name, &key, &apps) {
		return false
	}
	switch method {
	case SetAppSelectionMethodType:
		if !c.read(&vpnOnly) {
			return false
		}
	case SetAppRoutingMethodType, ApplyAppRoutingMethodType:
		if !c.read(&off, &vpnOnly, &disabled) {
			return false
		}
	}
	live, err := c.service.setAppSelection(name, key, apps, off, vpnOnly, disabled)
	if method == ApplyAppRoutingMethodType {
		return c.reply(err, live)
	}
	return c.reply(err)
}

func (c *commandStream) routes(method MethodType) bool {
	var name, key string
	var prefixes, subnets []string
	var restart bool
	if !c.read(&name, &key, &prefixes) {
		return false
	}
	if method != SetAllowedIPsMethodType && !c.read(&subnets) {
		return false
	}
	if !c.read(&restart) {
		return false
	}
	saved, restarted, err := c.service.setAllowedIPs(name, key, prefixes, subnets, method, restart)
	return c.reply(err, saved, restarted)
}

func (c *commandStream) replace(hasApproval bool) bool {
	var name, key string
	var cfg conf.Config
	// A legacy request cannot authorize interrupting an active tunnel.
	var restart bool
	if !c.read(&name, &key, &cfg) || (hasApproval && !c.read(&restart)) {
		return false
	}
	saved, restarted, err := c.service.replaceConfig(name, key, &cfg, restart)
	return c.reply(err, saved, restarted)
}

func (c *commandStream) toggle(call func(bool) (bool, error)) bool {
	var arg bool
	if !c.read(&arg) {
		return false
	}
	result, err := call(arg)
	return c.reply(err, result)
}
