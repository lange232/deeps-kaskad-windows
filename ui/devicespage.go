package ui

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/l18n"
	"github.com/lxn/walk"
)

var deviceNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,31}$`)

func (p *kaskadPage) buildDevices(parent walk.Container, b kaskadUI) (*walk.Composite, error) {
	box := b.frame(parent, kSurface)
	if b.err != nil {
		return nil, b.err
	}
	box.SetLayout(newKaskadLayout(kDevices))

	header := b.row(box)
	b.label(header, ktext("Devices", "Устройства"), kText, 22)
	if b.err == nil {
		_, b.err = walk.NewHSpacer(header)
	}
	p.deviceRefresh = b.button(header, ktext("Refresh", "Обновить"), false, p.refreshDevices)
	p.deviceAdd = b.button(header, ktext("Add device", "Добавить устройство"), true, p.startAddDevice)
	p.logout = b.button(header, ktext("Sign out", "Выйти"), false, p.signOut)
	if b.err == nil {
		p.deviceRefresh.SetMinMaxSize(walk.Size{Width: 88, Height: 32}, walk.Size{Width: 88, Height: 32})
		p.deviceAdd.SetMinMaxSize(walk.Size{Width: 154, Height: 32}, walk.Size{Width: 154, Height: 32})
		p.logout.SetMinMaxSize(walk.Size{Width: 74, Height: 32}, walk.Size{Width: 74, Height: 32})
	}

	listCard := b.cardFrame(box)
	listInner := b.column(listCard, 6, kCard)
	listHeader := b.row(listInner)
	b.label(listHeader, ktext("All devices", "Все устройства"), kMuted, 0)
	if b.err == nil {
		_, b.err = walk.NewHSpacer(listHeader)
	}
	p.deviceCount = b.label(listHeader, "", kMuted, 0)
	if b.err == nil {
		p.deviceList, b.err = newDeviceList(listInner, p.onDeviceSelected)
	}
	if b.err == nil {
		p.deviceList.SetMinMaxSize(walk.Size{Height: 96}, walk.Size{})
	}

	detailsCard := b.cardFrame(box)
	detailsInner := b.column(detailsCard, 14, kCard)
	nameRow := b.row(detailsInner)
	p.deviceName = b.label(nameRow, "—", kText, 16)
	p.deviceThisPC = b.label(nameRow, "", kAccent, 0)
	if b.err == nil {
		_, b.err = walk.NewHSpacer(nameRow)
	}
	p.deviceState = b.label(nameRow, "", kMuted, 0)

	fields := []struct {
		key   string
		label string
	}{
		{"remote", ktext("Last address", "Последний адрес")},
		{"internet", ktext("Internet", "Интернет")},
		{"exits", ktext("Subnets", "Подсети")},
	}
	if b.err == nil {
		values := b.column(detailsInner, 0, kCard)
		values.Layout().SetSpacing(2)
		for _, field := range fields {
			row := b.row(values)
			label := b.label(row, field.label, kMuted, 0)
			if b.err != nil {
				break
			}
			label.SetMinMaxSize(walk.Size{Width: 118}, walk.Size{Width: 118})
			value := b.label(row, "—", kText, 0)
			switch field.key {
			case "remote":
				p.deviceRemote = value
			case "internet":
				p.deviceInternet = value
			case "exits":
				p.deviceExits = value
			}
		}
	}
	if b.err == nil {
		p.deviceNote = b.label(detailsInner, "", kMuted, 0)
	}

	actions := b.row(box)
	p.deviceSave = b.button(actions, ktext("Save .conf", "Сохранить .conf"), false, p.saveSelectedConfig)
	p.deviceExitsBtn = b.button(actions, ktext("Exits", "Выходы"), false, p.manageExits)
	p.deviceSubnetsBtn = b.button(actions, ktext("Subnets", "Подсети"), false, p.manageSubnets)
	p.deviceTrafficBtn = b.button(actions, ktext("Traffic", "Трафик"), false, p.showTraffic)
	if b.err == nil {
		_, b.err = walk.NewHSpacer(actions)
	}
	p.deviceToggle = b.button(actions, ktext("Disable", "Отключить"), false, p.toggleConfig)
	p.deviceDelete = b.button(actions, ktext("Delete", "Удалить"), false, p.deleteConfig)
	for _, button := range []*walk.PushButton{p.deviceExitsBtn, p.deviceSubnetsBtn, p.deviceTrafficBtn, p.deviceToggle, p.deviceDelete} {
		if button != nil {
			button.SetMinMaxSize(walk.Size{Width: 74, Height: 32}, walk.Size{Width: 74, Height: 32})
		}
	}
	if p.deviceSave != nil {
		p.deviceSave.SetMinMaxSize(walk.Size{Width: 100, Height: 32}, walk.Size{Width: 100, Height: 32})
	}
	return box, b.err
}

func (p *kaskadPage) updateDevices(preferred int) {
	if p.deviceList == nil {
		return
	}
	rows := make([]deviceRow, 0, len(p.account.Configs))
	for _, cfg := range p.account.Configs {
		rows = append(rows, deviceRow{Config: cfg, ThisPC: cfg.ID == p.settings.OwnConfig.ID ||
			(p.settings.DeviceID != "" && strings.EqualFold(cfg.DeviceID, p.settings.DeviceID))})
	}
	p.deviceList.SetRows(rows)
	p.deviceCount.SetText(fmt.Sprintf(ktext("Configurations: %d", "Конфигурации: %d"), len(rows)))
	id := preferred
	if id == 0 {
		id = p.selectedDeviceID
	}
	if id == 0 {
		id = ownConfig(p.account, p.settings.DeviceID).ID
	}
	if id == 0 && len(rows) > 0 {
		id = rows[0].Config.ID
	}
	p.selectedDeviceID = id
	p.deviceList.SelectID(id)
	p.updateDeviceDetails()
}

func (p *kaskadPage) onDeviceSelected(index int) {
	if p.deviceList == nil || index < 0 || index >= p.deviceList.Count() {
		p.selectedDeviceID = 0
		p.updateDeviceDetails()
		return
	}
	p.selectedDeviceID = p.deviceList.rows[index].Config.ID
	p.configTarget = 0
	p.updateDeviceDetails()
	p.updateControls()
}

func (p *kaskadPage) selectedDevice() kaskad.Config {
	id := p.selectedDeviceID
	if id == 0 {
		id = p.configTarget
	}
	for _, cfg := range p.account.Configs {
		if cfg.ID == id {
			return cfg
		}
	}
	return kaskad.Config{}
}

func (p *kaskadPage) updateDeviceDetails() {
	cfg := p.selectedDevice()
	if p.deviceName == nil {
		return
	}
	if cfg.ID == 0 {
		p.deviceName.SetText(ktext("No devices", "Нет устройств"))
		p.deviceThisPC.SetText("")
		p.deviceState.SetText("")
		for _, label := range []*walk.TextLabel{p.deviceRemote, p.deviceInternet, p.deviceExits} {
			if label != nil {
				label.SetText("—")
			}
		}
		if p.deviceNote != nil {
			p.deviceNote.SetText("")
		}
	} else {
		p.deviceName.SetText(cfg.Name)
		if cfg.ID == p.settings.OwnConfig.ID ||
			(cfg.DeviceID != "" && strings.EqualFold(cfg.DeviceID, p.settings.DeviceID)) {
			p.deviceThisPC.SetText(ktext("This PC", "Этот ПК"))
		} else {
			p.deviceThisPC.SetText("")
		}
		if cfg.Enabled {
			p.deviceState.SetText(ktext("Enabled", "Включено"))
			kLabelColor(p.deviceState, kGreen)
		} else {
			p.deviceState.SetText(ktext("Disabled", "Отключено"))
			kLabelColor(p.deviceState, kMuted)
		}
		p.deviceRemote.SetText(valueOrDash(cfg.RemoteIP))
		if cfg.Internet {
			p.deviceInternet.SetText(ktext("Yes", "Да"))
		} else {
			p.deviceInternet.SetText(ktext("No", "Нет"))
		}
		p.deviceExits.SetText(fmt.Sprintf("%d", len(cfg.Exits)))
		if p.deviceNote != nil {
			p.deviceNote.SetText(fmt.Sprintf(ktext("Selected device %s. Actions apply to it.", "Выбрано устройство %s. Действия применяются к нему."), cfg.Name))
		}
		p.deviceToggle.SetText(ktext("Disable", "Отключить"))
		if !cfg.Enabled {
			p.deviceToggle.SetText(ktext("Enable", "Включить"))
		}
	}
	enabled := p.client != nil && !p.busy && cfg.ID > 0
	for _, button := range []*walk.PushButton{p.deviceSave, p.deviceExitsBtn, p.deviceSubnetsBtn, p.deviceTrafficBtn, p.deviceToggle, p.deviceDelete} {
		if button != nil {
			button.SetEnabled(enabled)
		}
	}
}

func valueOrDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "—"
	}
	return value
}

func deviceHandshakeText(epoch int64) string {
	if epoch <= 0 {
		return ktext("no handshake", "нет обмена")
	}
	elapsed := time.Since(time.Unix(epoch, 0))
	if elapsed < 0 {
		return time.Unix(epoch, 0).Local().Format("02.01.2006 15:04")
	}
	switch {
	case elapsed < time.Minute:
		return fmt.Sprintf(ktext("%d s ago", "%d с назад"), int(elapsed/time.Second))
	case elapsed < time.Hour:
		return fmt.Sprintf(ktext("%d min ago", "%d мин назад"), int(elapsed/time.Minute))
	default:
		return time.Unix(epoch, 0).Local().Format("02.01.2006 15:04")
	}
}

func (p *kaskadPage) startAddDevice() {
	if p.client == nil || p.busy {
		return
	}
	name, ok := promptDeviceName(p.Form())
	if !ok {
		return
	}
	p.createDevice(name)
}

func (p *kaskadPage) createDevice(name string) {
	client := p.client
	if client == nil {
		return
	}
	p.run(func() (func(), error) {
		created, err := client.CreateNamed(p.ctx, name)
		if err != nil {
			return nil, err
		}
		account, err := client.Me(p.ctx)
		if err != nil {
			return nil, err
		}
		return func() {
			p.setAccount(account, created.ID)
			p.status.SetText(ktext("Device created. Save its .conf to configure it.", "Устройство создано. Сохраните его .conf для настройки."))
		}, nil
	})
}

func (p *kaskadPage) saveSelectedConfig() {
	cfg := p.selectedDevice()
	client := p.client
	if client == nil || cfg.ID == 0 {
		return
	}
	p.run(func() (func(), error) {
		text, err := client.Download(p.ctx, cfg.ID)
		if err != nil {
			return nil, err
		}
		return func() { p.showSaveConfig(cfg, text) }, nil
	})
}

func (p *kaskadPage) showSaveConfig(cfg kaskad.Config, text string) {
	dlg := walk.FileDialog{
		Filter:   l18n.Sprintf("WireGuard configuration (*.conf)|*.conf|All Files (*.*)|*.*"),
		FilePath: cfg.Name + ".conf",
		Title:    l18n.Sprintf("Save configuration"),
	}
	if ok, _ := dlg.ShowSave(p.Form()); !ok {
		return
	}
	if !strings.HasSuffix(strings.ToLower(dlg.FilePath), ".conf") {
		dlg.FilePath += ".conf"
	}
	writeFileWithOverwriteHandling(p.Form(), dlg.FilePath, func(file *os.File) error {
		_, err := file.WriteString(text)
		return err
	})
	p.status.SetText(ktext("The saved file contains a private key.", "Сохранённый файл содержит приватный ключ."))
}

func (p *kaskadPage) refreshDevices() {
	if p.busy || p.devicesBusy || p.client == nil || !p.onDevices {
		return
	}
	client, id := p.client, p.selectedDeviceID
	p.devicesBusy = true
	go func() {
		account, err := client.Me(p.ctx)
		if p.ctx.Err() != nil {
			return
		}
		p.Synchronize(func() {
			if p.ctx.Err() != nil {
				return
			}
			p.devicesBusy = false
			if err == nil {
				p.setAccount(account, id)
			}
		})
	}()
}

func (p *kaskadPage) watchDevices() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			if p.ctx.Err() == nil {
				p.Synchronize(func() {
					if p.ctx.Err() == nil && p.onDevices && p.client != nil {
						p.refreshDevices()
					}
				})
			}
		}
	}
}
