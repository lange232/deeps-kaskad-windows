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
	var sockWrite net.Conn
	for i := 0; i < 1000; i++ {
		sockWrite, err = net.Dial("udp", "10.82.31.5:9999")
		if err == nil {
			defer sockWrite.Close()
			break
		}
		time.Sleep(time.Millisecond * 100)
	}
	if err != nil {
		t.Fatal(err)
	}
	var sockRead *net.UDPConn
	for i := 0; i < 1000; i++ {
		var listenAddress *net.UDPAddr
		listenAddress, err = net.ResolveUDPAddr("udp", "10.82.31.4:9999")
		if err != nil {
			continue
		}
		sockRead, err = net.ListenUDP("udp", listenAddress)
		if err == nil {
			defer sockRead.Close()
			break
		}
		time.Sleep(time.Millisecond * 100)
	}
	if err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	wait.Add(4)
	var doneSockWrite, doneTunWrite atomic.Bool
	// Each worker reports at most one failure, including during shutdown.
	failures := make(chan error, 4)
	go func() {
		defer wait.Done()
		buffer := append(token[:], 0, 0, 0, 0, 0, 0, 0, 0)
		for sendingIndex := uint64(0); !doneSockWrite.Load(); sendingIndex++ {
			binary.LittleEndian.PutUint64(buffer[32:], sendingIndex)
			_, err := sockWrite.Write(buffer[:])
			if err != nil {
				failures <- err
				return
			}
		}
	}()
	go func() {
		defer wait.Done()
		packet := [20 + 8 + 32 + 8]byte{
			0x45, 0, 0, 20 + 8 + 32 + 8,
			0, 0, 0, 0,
			0x80, 0x11, 0, 0,
			10, 82, 31, 5,
			10, 82, 31, 4,
			8888 >> 8, 8888 & 0xff, 9999 >> 8, 9999 & 0xff, 0, 8 + 32 + 8, 0, 0,
		}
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
			binary.BigEndian.PutUint16(packet[10:], ^(uint16(checksum>>16) + uint16(checksum&0xffff)))
			binary.LittleEndian.PutUint64(packet[20+8+32:], sendingIndex)
			n, err := tunDevice.Write(batch, 0)
			if err != nil {
				failures <- err
				return
			}
			if n == 0 {
				time.Sleep(time.Millisecond * 300)
			}
		}
	}()
	const packetsPerTest = 1 << 21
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
		}
	}()
	go func() {
		defer func() {
			doneTunWrite.Store(true)
			wait.Done()
		}()
		var expectedIndex uint64
		for i := uint64(0); i < packetsPerTest; {
			var buffer [(1 << 16) - 1]byte
			bytesRead, err := sockRead.Read(buffer[:])
			if err != nil {
				failures <- err
				return
			}
			if bytesRead < 0 || bytesRead > len(buffer) {
				continue
			}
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
		}
	}()
	go func() {
		wait.Wait()
		close(failures)
	}()
	if err, ok := <-failures; ok {
		doneSockWrite.Store(true)
		doneTunWrite.Store(true)
		sockRead.Close()
		sockWrite.Close()
		closeTun()
		wait.Wait()
		t.Fatal(err)
	}
}
