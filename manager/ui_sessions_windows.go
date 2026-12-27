// SPDX-License-Identifier: MIT
// Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.

package manager

import (
	"errors"
	"log"
	"os"
	"strconv"
	"sync"

	"deepskaskad/windows/ringlogger"
	"golang.org/x/sys/windows"
)

// Session numbers may be reused while a previous launcher is still exiting.
type uiSession struct {
	done chan struct{}
	proc *uiProcess
}

type uiSessions struct {
	path             string
	operatorGroupSid *windows.SID
	mu               sync.Mutex
	active           map[uint32]*uiSession
	workers          sync.WaitGroup
}

func newUISessions(path string) *uiSessions {
	sid, _ := windows.CreateWellKnownSid(windows.WinBuiltinNetworkConfigurationOperatorsSid)
	return &uiSessions{path: path, operatorGroupSid: sid, active: make(map[uint32]*uiSession)}
}

func (u *uiSessions) start(id uint32) {
	u.startWith(id, u.run)
}

func (u *uiSessions) startWith(id uint32, run func(uint32, *uiSession)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.active == nil || u.active[id] != nil {
		return
	}
	slot := &uiSession{done: make(chan struct{})}
	u.active[id] = slot
	u.workers.Go(func() {
		run(id, slot)
		u.mu.Lock()
		if u.active[id] == slot {
			delete(u.active, id)
		}
		u.mu.Unlock()
	})
}

func (u *uiSessions) logoff(id uint32) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if slot := u.active[id]; slot != nil {
		delete(u.active, id)
		slot.stop()
	}
}

func (slot *uiSession) stop() {
	close(slot.done)
	if slot.proc != nil {
		if err := slot.proc.Kill(); err != nil {
			log.Printf("Unable to stop UI process: %v", err)
		}
	}
}

func (u *uiSessions) stop() {
	u.mu.Lock()
	for _, slot := range u.active {
		slot.stop()
	}
	u.active = nil
	u.mu.Unlock()
	u.workers.Wait()
}

type uiConnection struct {
	*uiProcess
	reader, writer, events *os.File
	done                   <-chan struct{}
}

func (c *uiConnection) close() {
	c.reader.Close()
	c.writer.Close()
	c.events.Close()
	<-c.done
}

func (u *uiSessions) launch(id uint32, slot *uiSession, directory string, token windows.Token, admin bool) (*uiConnection, error) {
	// Child handles are needed only until CreateProcessAsUser returns.
	// On partial failure also release each allocated parent handle.
	var parent []*os.File
	defer func() {
		for _, f := range parent {
			f.Close()
		}
	}()
	reader, childWriter, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer childWriter.Close()
	parent = append(parent, reader)
	childReader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer childReader.Close()
	parent = append(parent, writer)
	childEvents, events, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer childEvents.Close()
	parent = append(parent, events)
	mapping, err := ringlogger.Global.ExportInheritableMappingHandle()
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(mapping)
	handles := []windows.Handle{windows.Handle(childReader.Fd()), windows.Handle(childWriter.Fd()), windows.Handle(childEvents.Fd()), mapping}
	args := []string{u.path, "/ui"}
	for _, handle := range handles {
		args = append(args, strconv.FormatUint(uint64(handle), 10))
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.active[id] != slot {
		return nil, errors.New("session has logged out")
	}
	log.Printf("Starting UI process for session %d", id)
	proc, err := launchUIProcess(u.path, args, directory, handles, token)
	if err != nil {
		return nil, err
	}
	slot.proc = proc
	parent = nil
	done := IPCServerListen(reader, writer, events, admin)
	return &uiConnection{uiProcess: proc, reader: reader, writer: writer, events: events, done: done}, nil
}
