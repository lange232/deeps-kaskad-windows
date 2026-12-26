package kaskad

import "slices"

// SubnetDraft keeps the panel's selection separate from pending switches.
type SubnetDraft struct {
	Rows    []Subnet
	changes map[int]bool
}

func (d *SubnetDraft) Refresh(rows []Subnet) {
	d.Rows = slices.Clone(rows)
	for id, enabled := range d.changes {
		index := slices.IndexFunc(rows, func(row Subnet) bool { return row.ID == id })
		if index < 0 || rows[index].Enabled == enabled {
			delete(d.changes, id)
		}
	}
}

func (d SubnetDraft) Dirty() bool { return len(d.changes) != 0 }

func (d SubnetDraft) Enabled(row Subnet) bool {
	if enabled, changed := d.changes[row.ID]; changed {
		return enabled
	}
	return row.Enabled
}

func (d *SubnetDraft) Toggle(row Subnet) {
	if _, changed := d.changes[row.ID]; changed {
		delete(d.changes, row.ID)
		return
	}
	if d.changes == nil {
		d.changes = make(map[int]bool)
	}
	d.changes[row.ID] = !row.Enabled
}

func (d SubnetDraft) IDs() []int {
	ids := make([]int, 0, len(d.Rows))
	for _, row := range d.Rows {
		if d.Enabled(row) {
			ids = append(ids, row.ID)
		}
	}
	return ids
}

func (d SubnetDraft) SelectedRows() []Subnet {
	rows := slices.Clone(d.Rows)
	for i, row := range rows {
		rows[i].Enabled = d.Enabled(row)
	}
	return rows
}

func (d *SubnetDraft) Commit() {
	for i, row := range d.Rows {
		d.Rows[i].Enabled = d.Enabled(row)
	}
	clear(d.changes)
}

// SameSubnetSelection reports whether two selected row snapshots describe the
// same subnets and switch states. Display names are ignored and row order does
// not matter.
func SameSubnetSelection(a, b []Subnet) bool {
	if len(a) != len(b) {
		return false
	}
	byID := make(map[int]Subnet, len(a))
	for _, row := range a {
		byID[row.ID] = row
	}
	for _, row := range b {
		other, ok := byID[row.ID]
		if !ok || other.Enabled != row.Enabled || other.Routes != row.Routes {
			return false
		}
	}
	return true
}

// CommitSelection makes the confirmed selection the baseline in the draft.
// Rows and switches outside that selection, which may have arrived while an
// apply was in flight, remain untouched.
func (d *SubnetDraft) CommitSelection(selected []Subnet) {
	confirmed := make(map[int]bool, len(selected))
	for _, row := range selected {
		confirmed[row.ID] = row.Enabled
	}
	for i := range d.Rows {
		if enabled, ok := confirmed[d.Rows[i].ID]; ok {
			d.Rows[i].Enabled = enabled
			delete(d.changes, d.Rows[i].ID)
		}
	}
	for id := range d.changes {
		if _, ok := confirmed[id]; ok {
			delete(d.changes, id)
		}
	}
}
