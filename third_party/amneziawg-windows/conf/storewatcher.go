/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2021 WireGuard LLC. All Rights Reserved.
 */

package conf

import "sync"

type StoreCallback struct {
	owner *storeListeners
	cb    func()
}

type storeListeners struct {
	mu        sync.Mutex
	callbacks map[*StoreCallback]struct{}
}

func (l *storeListeners) register(cb func()) *StoreCallback {
	// Complete the initial scan before exposing the callback to the watcher.
	cb()
	s := &StoreCallback{owner: l, cb: cb}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.callbacks == nil {
		l.callbacks = make(map[*StoreCallback]struct{})
	}
	l.callbacks[s] = struct{}{}
	return s
}

// Unregister prevents future snapshots from including cb. A notification
// already in progress may still call it.
func (cb *StoreCallback) Unregister() {
	if cb == nil || cb.owner == nil {
		return
	}
	l := cb.owner
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.callbacks, cb)
}

func (l *storeListeners) notify() {
	l.mu.Lock()
	snapshot := make([]func(), 0, len(l.callbacks))
	for s := range l.callbacks {
		snapshot = append(snapshot, s.cb)
	}
	l.mu.Unlock()
	for _, cb := range snapshot {
		cb()
	}
}
