package ui

import (
	"strings"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/l18n"
	"github.com/lxn/walk"
)

type kaskadRouteAction struct {
	text string
	run  func(index int, refresh func(int))
}

func kaskadRouteDialog(owner walk.Form, title, note string, labels func() []string, actions func(*walk.Dialog) []kaskadRouteAction) error {
	dlg, err := walk.NewDialog(owner)
	if err != nil {
		return err
	}
	defer dlg.Dispose()
	dlg.SetTitle(title)
	dlg.SetMinMaxSize(walk.Size{Width: 530, Height: 310}, walk.Size{})
	dlg.SetLayout(walk.NewVBoxLayout())
	hint, err := walk.NewTextLabel(dlg)
	if err != nil {
		return err
	}
	hint.SetText(note)
	list, err := walk.NewListBox(dlg)
	if err != nil {
		return err
	}
	refresh := func(i int) {
		items := labels()
		list.SetModel(items)
		if len(items) != 0 {
			list.SetCurrentIndex(min(max(i, 0), len(items)-1))
		}
	}
	refresh(0)
	row, err := kaskadRow(dlg)
	if err != nil {
		return err
	}
	for _, action := range actions(dlg) {
		if _, err := kaskadButton(row, action.text, func() { action.run(list.CurrentIndex(), refresh) }); err != nil {
			return err
		}
	}
	walk.NewHSpacer(row)
	cancel, err := kaskadButton(row, l18n.Sprintf("Cancel"), dlg.Cancel)
	if err != nil {
		return err
	}
	dlg.SetCancelButton(cancel)
	dlg.Run()
	return nil
}

func (p *kaskadPage) routeResult(id int, change func() error) {
	client, ownID := p.client, p.ownConfig().ID
	p.run(func() (func(), error) {
		if err := change(); err != nil {
			return nil, err
		}
		var exits []kaskad.Exit
		var exitErr error
		if id == ownID {
			exits, exitErr = p.readOwnExits(client, ownID)
		}
		return func() {
			p.status.SetText(ktext("Server settings saved. The local tunnel was not changed.", "Настройки на сервере сохранены. Локальный туннель не изменён."))
			if id == ownID && p.client == client && p.ownConfig().ID == ownID {
				p.cabinet.exits.setRows(exits, exitErr)
				p.loadDashboardDetails()
			}
		}, nil
	})
}

func (p *kaskadPage) manageExits() {
	client, id := p.client, p.selected().ID
	p.run(func() (func(), error) {
		exits, err := client.Exits(p.ctx, id)
		if err != nil {
			return nil, err
		}
		return func() { p.showExits(client, id, exits) }, nil
	})
}

func (p *kaskadPage) showExits(client *kaskad.Client, id int, exits []kaskad.Exit) {
	type change struct {
		pin   *int
		order []int
	}
	var pending change
	var apply bool
	labels := func() []string {
		items := make([]string, 0, len(exits))
		for _, exit := range exits {
			status := l18n.Sprintf("unknown")
			if exit.StatusFresh && exit.Alive != nil {
				switch {
				case !*exit.Alive:
					status = l18n.Sprintf("down")
				case exit.Degraded != nil && *exit.Degraded:
					status = l18n.Sprintf("degraded")
				default:
					status = l18n.Sprintf("available")
				}
			}
			parts := []string{exit.Name}
			if exit.Country != "" {
				parts = append(parts, exit.Country)
			}
			parts = append(parts, status)
			if exit.Current != nil && *exit.Current {
				parts = append(parts, l18n.Sprintf("in use"))
			}
			if exit.Pinned {
				parts = append(parts, l18n.Sprintf("pinned"))
			}
			items = append(items, strings.Join(parts, " — "))
		}
		return items
	}
	move := func(delta int) func(int, func(int)) {
		return func(i int, refresh func(int)) {
			j := i + delta
			if i >= 0 && j >= 0 && j < len(exits) {
				exits[i], exits[j] = exits[j], exits[i]
				refresh(j)
			}
		}
	}
	commit := func(c change, dlg *walk.Dialog) {
		pending, apply = c, true
		dlg.Accept()
	}
	err := kaskadRouteDialog(p.Form(), l18n.Sprintf("Internet exits"), l18n.Sprintf("Pin one exit, use automatic selection, or save a new priority order."), labels,
		func(dlg *walk.Dialog) []kaskadRouteAction {
			return []kaskadRouteAction{
				{l18n.Sprintf("Up"), move(-1)},
				{l18n.Sprintf("Down"), move(1)},
				{l18n.Sprintf("Save order"), func(_ int, _ func(int)) {
					if len(exits) != 0 {
						ids := make([]int, 0, len(exits))
						for _, exit := range exits {
							ids = append(ids, exit.ID)
						}
						commit(change{order: ids}, dlg)
					}
				}},
				{l18n.Sprintf("Pin"), func(i int, _ func(int)) {
					if i >= 0 {
						commit(change{pin: &exits[i].ID}, dlg)
					}
				}},
				{l18n.Sprintf("Automatic"), func(_ int, _ func(int)) {
					zero := 0
					commit(change{pin: &zero}, dlg)
				}},
			}
		})
	if err != nil {
		p.showError(err)
	} else if apply {
		p.routeResult(id, func() error {
			if pending.pin != nil {
				return client.Pin(p.ctx, id, *pending.pin)
			}
			return client.Order(p.ctx, id, pending.order)
		})
	}
}

func (p *kaskadPage) manageSubnets() {
	client, cfg := p.client, p.selected()
	p.run(func() (func(), error) {
		subnets, err := client.Subnets(p.ctx, cfg.ID)
		if err != nil {
			return nil, err
		}
		return func() { p.showSubnets(client, cfg, subnets) }, nil
	})
}

func (p *kaskadPage) showSubnets(client *kaskad.Client, cfg kaskad.Config, subnets []kaskad.Subnet) {
	labels := func() []string {
		items := make([]string, 0, len(subnets))
		for _, subnet := range subnets {
			state := l18n.Sprintf("off")
			if subnet.Enabled {
				state = l18n.Sprintf("on")
			}
			items = append(items, strings.Join([]string{subnet.Name, state, subnet.Routes}, " — "))
		}
		return items
	}
	note := l18n.Sprintf("Changes apply on the server. This client's routes and DNS stay unchanged.")
	if !cfg.Internet {
		note = l18n.Sprintf("Server only. New subnets require matching routes in the existing local profile.")
	}
	var apply bool
	err := kaskadRouteDialog(p.Form(), l18n.Sprintf("Subnets"), note, labels, func(dlg *walk.Dialog) []kaskadRouteAction {
		return []kaskadRouteAction{
			{l18n.Sprintf("Toggle selected"), func(i int, refresh func(int)) {
				if i >= 0 {
					subnets[i].Enabled = !subnets[i].Enabled
					refresh(i)
				}
			}},
			{l18n.Sprintf("Save"), func(_ int, _ func(int)) { apply = true; dlg.Accept() }},
		}
	})
	if err != nil {
		p.showError(err)
	} else if apply {
		ids := make([]int, 0, len(subnets))
		for _, subnet := range subnets {
			if subnet.Enabled {
				ids = append(ids, subnet.ID)
			}
		}
		p.routeResult(cfg.ID, func() error { return client.SetSubnets(p.ctx, cfg.ID, ids) })
	}
}
