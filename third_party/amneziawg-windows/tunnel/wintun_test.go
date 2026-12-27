/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2021 WireGuard LLC. All Rights Reserved.
 */

package tunnel_test

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/amnezia-vpn/amneziawg-go/v3/tun"

	"github.com/amnezia-vpn/amneziawg-windows/v3/elevate"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
)

func TestWintunOrdering(t *testing.T) {
	var tunDevice tun.Device
	err := elevate.DoAsSystem(func() error {
		var err error
		guid := windows.GUID{Data1: 12, Data2: 12, Data3: 12, Data4: [8]byte{12, 12, 12, 12, 12, 12, 12, 12}}
		tunDevice, err = tun.CreateTUNWithRequestedGUID("tunordertest", &guid, 1500)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	closeTun := sync.OnceFunc(func() { tunDevice.Close() })
	defer closeTun()
	nativeTunDevice := tunDevice.(*tun.NativeTun)
	luid := winipcfg.LUID(nativeTunDevice.LUID())
	ip, ipnet, _ := net.ParseCIDR("10.82.31.4/24")
	err = luid.SetIPAddresses([]net.IPNet{{IP: ip, Mask: ipnet.Mask}})
	if err != nil {
		t.Fatal(err)
	}
	err = luid.SetRoutes([]*winipcfg.RouteData{{Destination: *ipnet, NextHop: ipnet.IP, Metric: 0}})
	if err != nil {
		t.Fatal(err)
	}
	var token [32]byte
	_, err = rand.Read(token[:])
	if err != nil {
		t.Fatal(err)
	}
	// Use a single UDP flow. Packets injected by Wintun must be replies
	// to the sending socket, not unsolicited traffic to a separate listener.
	local := &net.UDPAddr{IP: ip, Port: 9999}
	peer := &net.UDPAddr{IP: net.IPv4(10, 82, 31, 5), Port: 8888}
	var socket *net.UDPConn
	for i := 0; i < 1000; i++ {
		socket, err = net.DialUDP("udp4", local, peer)
		if err == nil {
			break
		}
		time.Sleep(time.Millisecond * 100)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	var wait sync.WaitGroup
	wait.Add(4)
	started := time.Now()
	forward := &orderingProgress{direction: "UDP to Wintun", lastChange: started}
	reverse := &orderingProgress{direction: "Wintun to UDP", lastChange: started}
	var doneSockWrite, doneTunWrite atomic.Bool
	// Each worker reports at most one failure, including during shutdown.
	failures := make(chan error, 4)
	go func() {
		defer wait.Done()
		buffer := append(token[:], 0, 0, 0, 0, 0, 0, 0, 0)
		for sendingIndex := uint64(0); !doneSockWrite.Load(); sendingIndex++ {
			binary.LittleEndian.PutUint64(buffer[32:], sendingIndex)
			n, err := socket.Write(buffer[:])
			if err != nil {
				failures <- err
				return
			}
			if n == len(buffer) {
				forward.written.Add(1)
			}
		}
	}()
	go func() {
		defer wait.Done()
		packet := [20 + 8 + 32 + 8]byte{
			0x45, 0, 0, 20 + 8 + 32 + 8,
			0, 0, 0, 0,
			0x80, 0x11, 0, 0,
		}
		copy(packet[12:16], peer.IP.To4())
		copy(packet[16:20], local.IP.To4())
		binary.BigEndian.PutUint16(packet[20:], uint16(peer.Port))
		binary.BigEndian.PutUint16(packet[22:], uint16(local.Port))
		binary.BigEndian.PutUint16(packet[24:], uint16(len(packet)-20))
		copy(packet[28:], token[:])
		batch := [][]byte{packet[:]}
		for sendingIndex := uint64(0); !doneTunWrite.Load(); sendingIndex++ {
			binary.BigEndian.PutUint16(packet[4:], uint16(sendingIndex))
			var checksum uint32
			for i := 0; i < 20; i += 2 {
				if i != 10 {
					checksum += uint32(binary.BigEndian.Uint16(packet[i:]))
				}
			}
			// Adding the carry can itself overflow for some packet IDs.
			for checksum > 0xffff {
				checksum = (checksum & 0xffff) + (checksum >> 16)
			}
			binary.BigEndian.PutUint16(packet[10:], ^uint16(checksum))
			binary.LittleEndian.PutUint64(packet[20+8+32:], sendingIndex)
			n, err := tunDevice.Write(batch, 0)
			if err != nil {
				failures <- err
				return
			}
			if n == 0 {
				time.Sleep(time.Millisecond * 300)
			} else {
				reverse.written.Add(1)
			}
		}
	}()
	go func() {
		defer func() {
			doneSockWrite.Store(true)
			wait.Done()
		}()
		var expectedIndex uint64
		// NativeTun on Windows reads one packet per batch. Read returns
		// a packet count; sizes contains the byte length of each packet.
		batch := [][]byte{make([]byte, (1<<16)-1)}
		sizes := make([]int, len(batch))
		for i := uint64(0); i < packetsPerTest; {
			n, err := tunDevice.Read(batch, sizes, 0)
			if err != nil {
				failures <- err
				return
			}
			if n == 0 {
				continue
			}
			if n != 1 || sizes[0] < 0 || sizes[0] > len(batch[0]) {
				failures <- fmt.Errorf("invalid Wintun batch: count %d, size %d", n, sizes[0])
				return
			}
			forward.read.Add(1)
			packet := batch[0][:sizes[0]]
			tokenPos := bytes.Index(packet, token[:])
			if tokenPos == -1 || tokenPos+32+8 > len(packet) {
				continue
			}
			foundIndex := binary.LittleEndian.Uint64(packet[tokenPos+32:])
			if foundIndex < expectedIndex {
				failures <- fmt.Errorf("socket to tun: expected at least %d, received %d", expectedIndex, foundIndex)
				return
			}
			expectedIndex = foundIndex + 1
			i++
			forward.verified.Store(i)
		}
	}()
	go func() {
		defer func() {
			doneTunWrite.Store(true)
			wait.Done()
		}()
		var expectedIndex uint64
		var buffer [(1 << 16) - 1]byte
		for i := uint64(0); i < packetsPerTest; {
			bytesRead, err := socket.Read(buffer[:])
			if err != nil {
				failures <- err
				return
			}
			if bytesRead < 0 || bytesRead > len(buffer) {
				continue
			}
			reverse.read.Add(1)
			packet := buffer[:bytesRead]
			if len(packet) != 32+8 || !bytes.HasPrefix(packet, token[:]) {
				continue
			}
			foundIndex := binary.LittleEndian.Uint64(packet[32:])
			if foundIndex < expectedIndex {
				failures <- fmt.Errorf("tun to socket: expected at least %d, received %d", expectedIndex, foundIndex)
				return
			}
			expectedIndex = foundIndex + 1
			i++
			reverse.verified.Store(i)
		}
	}()
	go func() {
		wait.Wait()
		close(failures)
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	stop := func() {
		doneSockWrite.Store(true)
		doneTunWrite.Store(true)
		socket.Close()
		closeTun()
	}
	if err := monitorOrdering(ticker.C, failures, stop, forward, reverse); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s; %s", forward, reverse)
}
