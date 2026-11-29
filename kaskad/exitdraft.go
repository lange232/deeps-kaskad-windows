package kaskad

import (
	"context"
	"slices"
)

// ExitDraft separates the requested priority and pin from the panel's live
// current-exit indicator. Moving or pinning an exit never changes Current.
type ExitDraft struct {
	Rows     []Exit
	Pin      int
	saved    []int
	savedPin int
}

func NewExitDraft(rows []Exit) ExitDraft {
	d := ExitDraft{Rows: slices.Clone(rows)}
	for _, row := range rows {
		if row.Pinned {
			d.Pin = row.ID
			break
		}
	}
	d.saved, d.savedPin = d.IDs(), d.Pin
	return d
}

func (d ExitDraft) IDs() []int {
	ids := make([]int, len(d.Rows))
	for i, row := range d.Rows {
		ids[i] = row.ID
	}
	return ids
}

func (d ExitDraft) PinChanged() bool { return d.savedPin != d.Pin }

func (d ExitDraft) SavedPin() int { return d.savedPin }

func (d ExitDraft) Dirty() bool { return !slices.Equal(d.saved, d.IDs()) || d.PinChanged() }

// Refresh adopts the latest server state while keeping edits to order and pin
// independently. Removed exits cannot be part of a pending write.
func (d *ExitDraft) Refresh(rows []Exit) {
	fresh := NewExitDraft(rows)
	byID := make(map[int]Exit, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	if d.PinChanged() {
		if _, exists := byID[d.Pin]; d.Pin == 0 || exists {
			fresh.Pin = d.Pin
		}
	}
	if !slices.Equal(d.saved, d.IDs()) {
		fresh.Rows = fresh.Rows[:0]
		for _, old := range d.Rows {
			if row, exists := byID[old.ID]; exists {
				fresh.Rows = append(fresh.Rows, row)
				delete(byID, old.ID)
			}
		}
		for _, row := range rows {
			if _, added := byID[row.ID]; added {
				fresh.Rows = append(fresh.Rows, row)
			}
		}
	}
	*d = fresh
}

// Move removes the source and inserts it at a gap in the original list.
// Gap zero is before the first row; gap len(Rows) is after the last.
func (d *ExitDraft) Move(from, gap int) int {
	n := len(d.Rows)
	if from < 0 || from >= n || gap < 0 || gap > n {
		return -1
	}
	to := gap
	if to > from {
		to--
	}
	if to != from {
		row := d.Rows[from]
		if to < from {
			copy(d.Rows[to+1:from+1], d.Rows[to:from])
		} else {
			copy(d.Rows[from:to], d.Rows[from+1:to+1])
		}
		d.Rows[to] = row
	}
	return to
}

func (d *ExitDraft) TogglePin(index int) {
	if index >= 0 && index < len(d.Rows) {
		id := d.Rows[index].ID
		if d.Pin == id {
			id = 0
		}
		d.Pin = id
	}
}

// Save uses two independent API operations. Commit each successful part to
// the baseline so a failed second operation stays dirty and can be retried.
// Do not download or change any local tunnel configuration here.
func (d *ExitDraft) Save(ctx context.Context, client *Client, configID int) (orderSaved bool, err error) {
	ids := d.IDs()
	if !slices.Equal(d.saved, ids) {
		if err = client.Order(ctx, configID, ids); err != nil {
			return
		}
		d.saved, orderSaved = ids, true
	}
	if d.savedPin != d.Pin {
		if err = client.Pin(ctx, configID, d.Pin); err != nil {
			return
		}
		d.savedPin = d.Pin
	}
	return
}
