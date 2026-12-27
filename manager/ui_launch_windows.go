/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package manager

import (
	"log"
	"time"

	"deepskaskad/windows/elevate"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"golang.org/x/sys/windows"
)

func (u *uiSessions) run(session uint32, slot *uiSession) {
	operatorGroupSid := u.operatorGroupSid
	sessionDone := slot.done
	var userToken windows.Token
	err := windows.WTSQueryUserToken(session, &userToken)
	if err != nil {
		return
	}
	isAdmin := elevate.TokenIsElevatedOrElevatable(userToken)
	isOperator := false
	if !isAdmin && conf.AdminBool("LimitedOperatorUI") && operatorGroupSid != nil {
		linkedToken, err := userToken.GetLinkedToken()
		var impersonationToken windows.Token
		if err == nil {
			err = windows.DuplicateTokenEx(linkedToken, windows.TOKEN_QUERY, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &impersonationToken)
			linkedToken.Close()
		} else {
			err = windows.DuplicateTokenEx(userToken, windows.TOKEN_QUERY, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &impersonationToken)
		}
		if err == nil {
			isOperator, err = impersonationToken.IsMember(operatorGroupSid)
			isOperator = isOperator && err == nil
			impersonationToken.Close()
		}
	}
	if !isAdmin && !isOperator {
		userToken.Close()
		return
	}
	user, err := userToken.GetTokenUser()
	if err != nil {
		log.Printf("Unable to lookup user from token: %v", err)
		userToken.Close()
		return
	}
	username, domain, accType, err := user.User.Sid.LookupAccount("")
	if err != nil {
		log.Printf("Unable to lookup username from sid: %v", err)
		userToken.Close()
		return
	}
	if accType != windows.SidTypeUser {
		userToken.Close()
		return
	}
	userProfileDirectory, _ := userToken.GetUserProfileDirectory()
	// The UI runs with the user's own token, never elevated: a High
	// integrity interface cannot be killed from Task Manager and talks
	// to the shell through UIPI. Privilege stays in this service; the
	// adminUI flag below is the only privilege signal on the UI side.
	var runToken windows.Token
	if isAdmin && userToken.IsElevated() {
		filtered, err := userToken.GetLinkedToken()
		if err != nil {
			log.Printf("Unable to get the filtered user token, running the UI elevated: %v", err)
			runToken = userToken
		} else {
			runToken = filtered
			userToken.Close()
		}
	} else {
		runToken = userToken
	}
	defer runToken.Close()
	userToken = 0
	var retryDelay time.Duration
	for {
		if retryDelay > 0 {
			timer := time.NewTimer(retryDelay)
			select {
			case <-sessionDone:
				timer.Stop()
				return
			case <-timer.C:
			}
		}

		proc, err := u.launch(session, slot, userProfileDirectory, runToken, isAdmin)
		if err != nil {
			log.Printf("Unable to start manager UI process for user '%s@%s' for session %d: %v", username, domain, session, err)
			return
		}
		retryDelay = time.Second
		sessionIsDead := false
		if exitCode, err := proc.Wait(); err == nil {
			log.Printf("Exited UI process for user '%s@%s' for session %d with status %x", username, domain, session, exitCode)
			const STATUS_DLL_INIT_FAILED_LOGOFF = 0xC000026B
			sessionIsDead = exitCode == STATUS_DLL_INIT_FAILED_LOGOFF
			if exitCode == UIMissingWebView2ExitCode || exitCode == UINoWindowExitCode {
				retryDelay = 30 * time.Second
			}
		} else {
			log.Printf("Unable to wait for UI process for user '%s@%s' for session %d: %v", username, domain, session, err)
		}

		u.mu.Lock()
		slot.proc = nil
		u.mu.Unlock()
		proc.close()
		if sessionIsDead {
			return
		}
	}
}
