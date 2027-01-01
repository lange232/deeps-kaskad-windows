/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package manager

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	// Keep the whole restore within the installer's one-minute budget.
	restoreManagerTimeout      = 45 * time.Second
	restoreManagerPollInterval = 200 * time.Millisecond
)

var errRestoreManagerStartTimeout = errors.New("timed out starting manager service")

// RestoreManagerService is the quiet MSI custom-action entry point. It creates
// or starts the manager only when needed and succeeds only after the service
// has actually reached Running before the deadline.
func RestoreManagerService() error {
	deadline := time.Now().Add(restoreManagerTimeout)
	m, err := serviceManager()
	if err != nil {
		return err
	}
	service, err := m.OpenService(managerServiceName)
	switch {
	case err == nil:
		status, queryErr := service.Query()
		if queryErr != nil {
			service.Close()
			return queryErr
		}
		if !time.Now().Before(deadline) {
			service.Close()
			return timeoutError()
		}
		switch status.State {
		case svc.Running:
			service.Close()
			return nil
		case svc.StartPending:
			err := waitManagerServiceRunning(service, deadline)
			service.Close()
			return err
		case svc.Stopped:
			if deleteErr := service.Delete(); deleteErr != nil && !errors.Is(deleteErr, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
				service.Close()
				return deleteErr
			}
			service.Close()
			if err := waitForServiceRemovalUntil(m, managerServiceName, deadline); err != nil {
				return err
			}
		default:
			service.Close()
			return fmt.Errorf("manager service state %d before start", status.State)
		}
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
	case errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE):
		if err := waitForServiceRemovalUntil(m, managerServiceName, deadline); err != nil {
			return err
		}
	default:
		return err
	}

	if !time.Now().Before(deadline) {
		return timeoutError()
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	service, err = m.CreateService(managerServiceName, path, managerServiceConfig(), "/managerservice")
	if err != nil {
		return err
	}
	if err := startManagerServiceUntil(service, deadline); err != nil {
		if !errors.Is(err, errRestoreManagerStartTimeout) {
			service.Close()
		}
		return err
	}
	err = waitManagerServiceRunning(service, deadline)
	service.Close()
	return err
}

func timeoutError() error {
	return fmt.Errorf("manager service did not reach Running within %s", restoreManagerTimeout)
}

func startManagerServiceUntil(service *mgr.Service, deadline time.Time) error {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return timeoutError()
	}
	result := make(chan error, 1)
	go func() {
		result <- service.Start()
	}()
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case err := <-result:
		return err
	case <-timer.C:
		// The process exits after reporting the error; leave the handle open
		// because StartService may still be using it.
		return errRestoreManagerStartTimeout
	}
}

func waitManagerServiceRunning(service *mgr.Service, deadline time.Time) error {
	for {
		if !time.Now().Before(deadline) {
			return timeoutError()
		}
		status, err := service.Query()
		if err != nil {
			return err
		}
		if !time.Now().Before(deadline) {
			return timeoutError()
		}
		switch status.State {
		case svc.Running:
			return nil
		case svc.StartPending:
		default:
			return fmt.Errorf("manager service state %d after start", status.State)
		}
		remaining := time.Until(deadline)
		if remaining > restoreManagerPollInterval {
			remaining = restoreManagerPollInterval
		}
		if remaining <= 0 {
			return timeoutError()
		}
		time.Sleep(remaining)
	}
}
