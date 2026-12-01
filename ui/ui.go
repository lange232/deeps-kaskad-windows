/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package ui

import (
	"fmt"
	"log"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"

	"deepskaskad/windows/l18n"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/version"
)

var (
	noTrayAvailable              = false
	shouldQuitManagerWhenExiting = false
	IsAdmin                      = false // A global, because this really is global for the process
)

func RunUI() {
	log.Printf("Native UI: starting")
	runtime.LockOSThread()
	windows.SetProcessPriorityBoost(windows.CurrentProcess(), false)
	defer func() {
		if err := recover(); err != nil {
			log.Printf("Native UI: panic: %v\n%s", err, debug.Stack())
			showErrorCustom(nil, "Panic", fmt.Sprint(err, "\n\n", string(debug.Stack())))
			panic(err)
		}
	}()

	var (
		err  error
		mtw  *ManageTunnelsWindow
		tray *Tray
	)

	startupDone := make(chan struct{})
	go func() {
		select {
		case <-startupDone:
			return
		case <-time.After(15 * time.Second):
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			log.Printf("Native UI: startup is still blocked after 15s; goroutine dump follows")
			for i, line := range strings.Split(string(buf[:n]), "\n") {
				if i >= 200 {
					log.Printf("Native UI: goroutine dump truncated")
					break
				}
				log.Printf("Native UI: %s", line)
			}
		}
	}()

	attempts := 0
	for mtw == nil {
		attempts++
		mtw, err = NewManageTunnelsWindow()
		if err != nil {
			if attempts == 1 || attempts%10 == 0 {
				log.Printf("Native UI: window creation attempt %d failed: %v", attempts, err)
			}
			time.Sleep(time.Millisecond * 400)
		}
	}
	log.Printf("Native UI: window is ready")

	for tray == nil {
		tray, err = NewTray(mtw)
		if err != nil {
			if version.OsIsCore() {
				noTrayAvailable = true
				break
			}
			time.Sleep(time.Millisecond * 400)
		}
	}

	manager.IPCClientRegisterManagerStopping(func() {
		mtw.Synchronize(func() {
			walk.App().Exit(0)
		})
	})

	if tray == nil {
		log.Printf("Native UI: tray is unavailable; starting minimized")
		win.ShowWindow(mtw.Handle(), win.SW_MINIMIZE)
	} else {
		log.Printf("Native UI: tray is ready")
	}

	close(startupDone)
	log.Printf("Native UI: entering the message loop")
	mtw.Run()
	if tray != nil {
		tray.Dispose()
	}
	mtw.Dispose()

	if shouldQuitManagerWhenExiting {
		_, err := manager.IPCClientQuit(true)
		if err != nil {
			showErrorCustom(nil, l18n.Sprintf("Error Exiting AmneziaWG"), l18n.Sprintf("Unable to exit service due to: %v. You may want to stop AmneziaWG from the service manager.", err))
		}
	}
}

func onQuit() {
	shouldQuitManagerWhenExiting = true
	walk.App().Exit(0)
}

func showError(err error, owner walk.Form) bool {
	if err == nil {
		return false
	}

	showErrorCustom(owner, l18n.Sprintf("Error"), err.Error())

	return true
}

func showErrorCustom(owner walk.Form, title, message string) {
	walk.MsgBox(owner, title, message, walk.MsgBoxIconError)
}

func showWarningCustom(owner walk.Form, title, message string) {
	walk.MsgBox(owner, title, message, walk.MsgBoxIconWarning)
}
