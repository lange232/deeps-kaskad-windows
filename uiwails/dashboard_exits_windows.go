//go:build windows

package uiwails

import (
	"context"
	"net/http"
	"slices"
	"time"

	"deepskaskad/windows/kaskad"
)

func (host *dashboardHost) handleExitPin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID int `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if index := slices.IndexFunc(host.exits.Rows, func(row kaskad.Exit) bool { return row.ID == body.ID }); index >= 0 {
		host.exits.TogglePin(index)
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleExitMove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID    int `json:"id"`
		Delta int `json:"delta"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Delta == 0 || body.Delta > 1 || body.Delta < -1 {
		invalidRequest(w)
		return
	}
	host.mu.Lock()
	if host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	index := slices.IndexFunc(host.exits.Rows, func(row kaskad.Exit) bool { return row.ID == body.ID })
	if index >= 0 {
		gap := index + body.Delta
		if body.Delta > 0 {
			gap++
		}
		host.exits.Move(index, gap)
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleExitReorder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID    int `json:"id"`
		Index int `json:"index"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	host.mu.Lock()
	if len(host.exits.Rows) == 0 || body.Index < 0 || body.Index >= len(host.exits.Rows) ||
		!host.exitsLoaded || host.busy != "" || host.client == nil || !host.panelMode() || host.own.ID <= 0 {
		host.mu.Unlock()
		invalidRequest(w)
		return
	}
	from := slices.IndexFunc(host.exits.Rows, func(row kaskad.Exit) bool { return row.ID == body.ID })
	if from >= 0 {
		gap := body.Index
		if gap > from {
			gap++
		}
		host.exits.Move(from, gap)
	}
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleExitApply(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	host.mu.Lock()
	if host.busy != "" || host.client == nil || !host.panelMode() || host.own.ID <= 0 || !host.exitsLoaded || !host.exits.Dirty() {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	draft, client, id := host.exits, host.client, host.own.ID
	host.busy, host.exitsErr = opExits, nil
	host.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := draft.Save(ctx, client, id)

		host.mu.Lock()
		host.busy = ""
		if host.client == client && host.own.ID == id {
			host.exits = draft
			host.exitsErr = err
			host.exitOrderRevision++
		}
		host.mu.Unlock()
		if err == nil {
			host.requestPanelRefresh()
		}
	}()
	writeState(w, host)
}
