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
