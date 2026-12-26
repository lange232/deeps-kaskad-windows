//go:build windows

package uiwails

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"

	"deepskaskad/windows/ringlogger"
	"deepskaskad/windows/uiwails/dashboard"
)

func (host *dashboardHost) handleLog(w http.ResponseWriter, r *http.Request) {
	cursor := ringlogger.CursorAll
	if raw := r.URL.Query().Get("cursor"); raw != "" && raw != "all" {
		if value, err := strconv.ParseUint(raw, 10, 32); err == nil {
			cursor = uint32(value)
		}
	}

	payload := struct {
		Cursor uint32              `json:"cursor"`
		Lines  []dashboard.LogLine `json:"lines"`
	}{Lines: []dashboard.LogLine{}}
	if ringlogger.Global != nil {
		items, next := ringlogger.Global.FollowFromCursor(cursor)
		payload.Cursor = next
		for _, item := range items {
			payload.Lines = append(payload.Lines, dashboard.LogLine{
				Time: item.Stamp.Format("15:04:05"),
				Text: item.Line,
			})
		}
		payload.Lines = dashboard.TailLog(payload.Lines, 800)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func (host *dashboardHost) handleLogCopy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Text != "" && host.app != nil {
		host.app.Clipboard.SetText(body.Text)
	}
	writeState(w, host)
}

func (host *dashboardHost) handleLogSave(w http.ResponseWriter, r *http.Request) {
	if !decodeBody(w, r, nil) {
		return
	}
	path, err := host.pickLogTarget()
	if err != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, err.Error())
		writeState(w, host)
		return
	}
	if path == "" {
		writeState(w, host)
		return
	}
	if ringlogger.Global == nil {
		host.setAdvancedNotice(dashboard.MessageWarning,
			ktext("The log is not available.", "Журнал недоступен."))
		writeState(w, host)
		return
	}

	file, err := os.Create(path)
	if err == nil {
		_, err = ringlogger.Global.WriteTo(file)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		host.setAdvancedNotice(dashboard.MessageWarning, fmt.Sprintf(
			ktext("Unable to save the log: %v", "Не удалось сохранить журнал: %v"), err))
	} else {
		host.setAdvancedNotice(dashboard.MessageInfo,
			ktext("The log has been saved.", "Журнал сохранён."))
	}
	writeState(w, host)
}
