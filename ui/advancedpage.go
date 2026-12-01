package ui

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"deepskaskad/windows/l18n"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/ringlogger"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// advancedPage is the dark replacement for the native Tunnels/Log tab widget.
// The original TunnelsPage and LogPage stay alive as data/action backends;
// their native controls are kept hidden.
type advancedPage struct {
	*walk.Composite
	ctx    context.Context
	cancel context.CancelFunc

	tunnels *TunnelsPage
	log     *LogPage
	section int

	tunnelsBox, logBox *walk.Composite
	name, state, crumb *walk.TextLabel
	connect, edit      *walk.PushButton
	delete, add        *walk.PushButton
	makePrimary        *walk.PushButton
	onMakePrimary      func(name string, panel bool)
	primaryTunnel      func() string
	importBtn          *walk.PushButton
	exportBtn          *walk.PushButton
	details            map[string]*walk.TextLabel

	logView   *walk.TextEdit
	logStatus *walk.TextLabel
	lastLog   string

	testDriver *testDriverPage

	tunnelChangedCB  *manager.TunnelChangeCallback
	tunnelsChangedCB *manager.TunnelsChangeCallback
	onTunnelsChanged func()
	ownTunnel        func() string
}

const (
	advancedTunnels = iota
	advancedLog
	advancedTestDriver
)

// isOwn reports whether the tunnel is this PC's local configuration, which is
// shown on its own page instead of the Advanced list.
func (p *advancedPage) isOwn(name string) bool {
	return p.ownTunnel != nil && strings.EqualFold(name, p.ownTunnel())
}

func newAdvancedPage(parent walk.Container, tunnels *TunnelsPage, log *LogPage) (*advancedPage, error) {
	var disposables walk.Disposables
	defer disposables.Treat()

	page, err := walk.NewComposite(parent)
	if err != nil {
		return nil, err
	}
	disposables.Add(page)
	p := &advancedPage{Composite: page, tunnels: tunnels, log: log, details: make(map[string]*walk.TextLabel)}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.Disposing().Attach(func() { p.cancel() })
	page.SetLayout(newKaskadLayout(kAdvanced))
	b := kaskadUI{}
	b.surface(page, kSurface)

	if p.tunnelsBox, err = p.buildTunnels(page, b); err != nil {
		return nil, err
	}
	if p.logBox, err = p.buildLog(page, b); err != nil {
		return nil, err
	}
	if p.testDriver, err = p.buildTestDriver(page); err != nil {
		return nil, err
	}
	p.logBox.SetVisible(false)
	p.testDriver.SetVisible(false)
	if b.err != nil {
		return nil, b.err
	}

	p.tunnelChangedCB = manager.IPCClientRegisterTunnelChange(func(tunnel *manager.Tunnel, state, globalState manager.TunnelState, err error) {
		if p.ctx.Err() == nil {
			p.Synchronize(p.refreshTunnels)
		}
	})
	p.tunnelsChangedCB = manager.IPCClientRegisterTunnelsChange(func() {
		if p.ctx.Err() == nil {
			p.Synchronize(p.refreshTunnels)
		}
	})
	go p.watchLog()
	disposables.Spare()
	return p, nil
}

func (p *advancedPage) buildTunnels(parent walk.Container, b kaskadUI) (*walk.Composite, error) {
	box := b.frame(parent, kSurface)
	if b.err != nil {
		return nil, b.err
	}
	box.SetLayout(newKaskadLayout(kAdvancedTunnels))

	detailsCard := b.cardFrame(box)
	detailsInner := b.column(detailsCard, 12, kCard)
	nameRow := b.row(detailsInner)
	p.name = b.label(nameRow, "—", kText, 15)
	if b.err == nil {
		_, b.err = walk.NewHSpacer(nameRow)
	}
	p.state = b.label(nameRow, "", kMuted, 0)
	p.connect = b.button(nameRow, ktext("Connect", "Подключить"), true, p.toggleSelected)
	if b.err == nil {
		p.connect.SetMinMaxSize(walk.Size{Width: 126, Height: 32}, walk.Size{Width: 126, Height: 32})
	}
	p.crumb = b.label(detailsInner, "", kMuted, 0)
	if b.err == nil {
		_, b.err = walk.NewVSpacerFixed(detailsInner, 2)
	}

	gridFrame := b.frame(detailsInner, kCard)
	if b.err == nil {
		grid := walk.NewGridLayout()
		grid.SetMargins(walk.Margins{})
		grid.SetSpacing(4)
		grid.SetAlignment(walk.AlignHNearVNear)
		gridFrame.SetLayout(grid)
		fields := []struct{ key, label string }{
			{"endpoint", ktext("Endpoint", "Endpoint")},
			{"addresses", ktext("Addresses", "Адреса")},
			{"dns", ktext("DNS", "DNS")},
			{"allowed", ktext("Allowed", "Разрешено")},
			{"handshake", ktext("Handshake", "Обмен")},
			{"traffic", ktext("Traffic", "Трафик")},
		}
		for i, field := range fields {
			label, err := walk.NewTextLabel(gridFrame)
			if err != nil {
				b.err = err
				break
			}
			label.SetText(field.label)
			kLabelColor(label, kMuted)
			label.SetMinMaxSize(walk.Size{Width: 88}, walk.Size{})
			value, err := walk.NewTextLabel(gridFrame)
			if err != nil {
				b.err = err
				break
			}
			value.SetText("—")
			kLabelColor(value, kText)
			p.details[field.key] = value
			col := (i % 2) * 2
			grid.SetRange(label, walk.Rectangle{X: col, Y: i / 2, Width: 1, Height: 1})
			grid.SetRange(value, walk.Rectangle{X: col + 1, Y: i / 2, Width: 1, Height: 1})
		}
	}
	if b.err == nil {
		_, b.err = walk.NewVSpacer(detailsInner)
	}

	actions := b.row(box)
	p.edit = b.button(actions, ktext("Edit", "Изменить"), false, func() { p.tunnels.onEditTunnel() })
	p.delete = b.button(actions, ktext("Delete", "Удалить"), false, func() { p.tunnels.onDelete() })
	if b.err == nil {
		_, b.err = walk.NewHSpacer(actions)
	}
	p.add = b.button(actions, ktext("Add", "Добавить"), false, func() { p.tunnels.onAddTunnel() })
	p.importBtn = b.button(actions, ktext("Import", "Импорт"), false, func() { p.tunnels.onImport() })
	p.exportBtn = b.button(actions, ktext("Export", "Экспорт"), false, func() { p.tunnels.onExportTunnels() })
	p.makePrimary = b.button(actions, ktext("Make primary", "Сделать основным"), false, p.makeSelectedPrimary)
	for _, button := range []*walk.PushButton{p.edit, p.delete, p.add, p.importBtn, p.exportBtn} {
		if button != nil {
			button.SetMinMaxSize(walk.Size{Width: 82, Height: 32}, walk.Size{Width: 82, Height: 32})
			button.SetVisible(IsAdmin)
		}
	}
	if p.makePrimary != nil {
		p.makePrimary.SetMinMaxSize(walk.Size{Width: 150, Height: 32}, walk.Size{Width: 150, Height: 32})
	}
	return box, b.err
}

func (p *advancedPage) buildLog(parent walk.Container, b kaskadUI) (*walk.Composite, error) {
	box := b.column(parent, 24, kSurface)
	if b.err != nil {
		return nil, b.err
	}
	card := b.cardFrame(box)
	inner := b.column(card, 12, kCard)
	header := b.row(inner)
	b.label(header, ktext("Log", "Журнал"), kText, 12)
	if b.err == nil {
		_, b.err = walk.NewHSpacer(header)
	}
	p.logStatus = b.label(header, ktext("Updates automatically", "Обновляется автоматически"), kMuted, 0)
	copyBtn := b.button(header, ktext("Copy", "Копировать"), false, p.copyLog)
	saveBtn := b.button(header, ktext("Save", "Сохранить"), false, p.saveLog)
	if b.err == nil {
		copyBtn.SetMinMaxSize(walk.Size{Width: 92, Height: 30}, walk.Size{Width: 92, Height: 30})
		saveBtn.SetMinMaxSize(walk.Size{Width: 92, Height: 30}, walk.Size{Width: 92, Height: 30})
	}
	if b.err == nil {
		p.logView, b.err = walk.NewTextEditWithStyle(inner, win.WS_VSCROLL|win.ES_MULTILINE|win.ES_READONLY|win.ES_AUTOVSCROLL)
	}
	if b.err == nil {
		p.logView.SetReadOnly(true)
		p.logView.SetTextColor(kText)
		if !kHighContrast() {
			win.SetWindowTheme(p.logView.Handle(), windows.StringToUTF16Ptr("DarkMode_Explorer"), nil)
		}
		if font, err := walk.NewFont("Consolas", 9, 0); err == nil {
			p.logView.SetFont(font)
		}
		h := p.logView.Handle()
		ex := win.GetWindowLong(h, win.GWL_EXSTYLE)
		win.SetWindowLong(h, win.GWL_EXSTYLE, ex&^win.WS_EX_CLIENTEDGE)
		win.SetWindowPos(h, 0, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE|win.SWP_FRAMECHANGED)
		b.surface(p.logView, kCard)
	}
	return box, b.err
}

func (p *advancedPage) show(section int) {
	p.section = section
	p.tunnelsBox.SetVisible(section == advancedTunnels)
	p.logBox.SetVisible(section == advancedLog)
	p.testDriver.SetVisible(section == advancedTestDriver)
	switch section {
	case advancedTunnels:
		p.refreshTunnels()
	case advancedLog:
		p.refreshLog(true)
	case advancedTestDriver:
		p.testDriver.refresh()
	}
}

func (p *advancedPage) onVisible() {
	p.show(p.section)
}

func (p *advancedPage) showTunnel(name string) {
	p.show(advancedTunnels)
	p.selectTunnel(name)
}

func (p *advancedPage) refreshTunnels() {
	if p.ctx.Err() != nil {
		return
	}
	if p.ownTunnel != nil {
		p.tunnels.listView.model.panelName = p.ownTunnel()
	}
	p.tunnels.listView.Load(false)
	tunnels := p.tunnels.listView.model.tunnels
	selected := p.selectedName()
	if selected == "" && len(tunnels) > 0 {
		selected = tunnels[0].Name
	}
	if selected != "" {
		p.selectTunnel(selected)
	} else {
		p.showEmptyDetails()
	}
	if p.onTunnelsChanged != nil {
		p.onTunnelsChanged()
	}
}

func (p *advancedPage) tunnelCrumb(name string) string {
	if p.isOwn(name) {
		return ktext("Advanced · Tunnels · panel profile", "Дополнительно · Туннели · профиль панели")
	}
	return ktext("Advanced · Tunnels", "Дополнительно · Туннели")
}

func (p *advancedPage) isPrimary(name string) bool {
	return p.primaryTunnel != nil && strings.EqualFold(name, p.primaryTunnel())
}

func (p *advancedPage) makeSelectedPrimary() {
	tunnel := p.tunnels.listView.CurrentTunnel()
	if tunnel == nil || p.onMakePrimary == nil {
		return
	}
	p.onMakePrimary(tunnel.Name, p.isOwn(tunnel.Name))
}

func (p *advancedPage) selectedName() string {
	tunnel := p.tunnels.listView.CurrentTunnel()
	if tunnel == nil {
		return ""
	}
	return tunnel.Name
}

func (p *advancedPage) selectTunnel(name string) {
	for i := range p.tunnels.listView.model.tunnels {
		if p.tunnels.listView.model.tunnels[i].Name == name {
			tunnel := p.tunnels.listView.model.tunnels[i]
			p.tunnels.listView.selectTunnel(name)
			p.refreshDetails(&tunnel)
			return
		}
	}
	p.showEmptyDetails()
}

type sidebarTunnelRow struct {
	Name  string
	State manager.TunnelState
}

func (p *advancedPage) sidebarTunnels() []sidebarTunnelRow {
	rows := make([]sidebarTunnelRow, 0, len(p.tunnels.listView.model.tunnels))
	for i := range p.tunnels.listView.model.tunnels {
		if p.isOwn(p.tunnels.listView.model.tunnels[i].Name) {
			continue
		}
		state, err := p.tunnels.listView.model.tunnels[i].State()
		if err != nil {
			state = manager.TunnelUnknown
		}
		rows = append(rows, sidebarTunnelRow{Name: p.tunnels.listView.model.tunnels[i].Name, State: state})
	}
	return rows
}

func (p *advancedPage) importTunnels() {
	p.tunnels.onImport()
}

func (p *advancedPage) toggleSelected() {
	tunnel := p.tunnels.listView.CurrentTunnel()
	if tunnel == nil {
		return
	}
	go func() {
		oldState, err := tunnel.Toggle()
		if p.ctx.Err() == nil {
			p.Synchronize(func() {
				p.refreshTunnels()
				if err != nil {
					if oldState == manager.TunnelUnknown {
						showErrorCustom(p.Form(), l18n.Sprintf("Failed to determine tunnel state"), err.Error())
					} else if oldState == manager.TunnelStopped {
						showErrorCustom(p.Form(), l18n.Sprintf("Failed to activate tunnel"), err.Error())
					} else {
						showErrorCustom(p.Form(), l18n.Sprintf("Failed to deactivate tunnel"), err.Error())
					}
				}
			})
		}
	}()
}

func (p *advancedPage) refreshDetails(tunnel *manager.Tunnel) {
	if tunnel == nil {
		p.showEmptyDetails()
		return
	}
	config, err := tunnel.StoredConfig()
	if err != nil {
		p.showEmptyDetails()
		return
	}
	runtime := config
	if live, err := tunnel.RuntimeConfig(); err == nil {
		runtime = live
	}
	state, _ := tunnel.State()
	label, color, _ := stateBadge(state)
	p.name.SetText(tunnel.Name)
	p.crumb.SetText(p.tunnelCrumb(tunnel.Name))
	p.state.SetText(label)
	kLabelColor(p.state, color)
	p.connect.SetText(ktext("Connect", "Подключить"))
	if state == manager.TunnelStarted || state == manager.TunnelStarting {
		p.connect.SetText(ktext("Disconnect", "Отключить"))
	}
	p.connect.SetEnabled(state == manager.TunnelStarted || state == manager.TunnelStopped)
	own := p.isOwn(tunnel.Name)
	p.edit.SetEnabled(IsAdmin && !own)
	p.delete.SetEnabled(IsAdmin && !own)
	if p.makePrimary != nil {
		p.makePrimary.SetEnabled(p.onMakePrimary != nil && (own || !p.isPrimary(tunnel.Name)))
	}
	p.setDetail("endpoint", "—")
	p.setDetail("addresses", joinAddresses(config.Interface.Addresses))
	p.setDetail("dns", joinIPs(config.Interface.DNS))
	p.setDetail("allowed", "—")
	p.setDetail("handshake", "—")
	p.setDetail("traffic", "—")
	if len(config.Peers) > 0 {
		if endpoint := endpointString(config.Peers[0].Endpoint); endpoint != "" {
			p.setDetail("endpoint", endpoint)
		}
		allowed := make([]string, 0, len(config.Peers[0].AllowedIPs))
		for _, prefix := range config.Peers[0].AllowedIPs {
			allowed = append(allowed, prefix.String())
		}
		if len(allowed) > 0 {
			p.setDetail("allowed", strings.Join(allowed, ", "))
		}
	}
	if len(runtime.Peers) > 0 {
		peer := runtime.Peers[0]
		if !peer.LastHandshakeTime.IsEmpty() {
			p.setDetail("handshake", peer.LastHandshakeTime.String())
		}
		p.setDetail("traffic", fmt.Sprintf("↑ %s  ↓ %s", transferText(uint64(peer.TxBytes)), transferText(uint64(peer.RxBytes))))
	}
}

func (p *advancedPage) setDetail(key, value string) {
	if label := p.details[key]; label != nil {
		label.SetText(value)
	}
}

func (p *advancedPage) showEmptyDetails() {
	p.name.SetText(ktext("No tunnels", "Нет туннелей"))
	p.crumb.SetText(ktext("Advanced · Tunnels", "Дополнительно · Туннели"))
	kLabelColor(p.state, kMuted)
	p.state.SetText("")
	p.connect.SetText(ktext("Connect", "Подключить"))
	p.connect.SetEnabled(false)
	p.edit.SetEnabled(false)
	p.delete.SetEnabled(false)
	if p.makePrimary != nil {
		p.makePrimary.SetEnabled(false)
	}
	for _, label := range p.details {
		label.SetText("—")
	}
}

func endpointString(endpoint conf.Endpoint) string {
	if endpoint.Host == "" {
		return ""
	}
	if endpoint.Port == 0 {
		return endpoint.Host
	}
	return net.JoinHostPort(endpoint.Host, fmt.Sprintf("%d", endpoint.Port))
}

func joinAddresses(addresses []conf.IPCidr) string {
	values := make([]string, 0, len(addresses))
	for _, address := range addresses {
		values = append(values, address.String())
	}
	if len(values) == 0 {
		return "—"
	}
	return strings.Join(values, ", ")
}

func joinIPs(ips []net.IP) string {
	values := make([]string, 0, len(ips))
	for _, ip := range ips {
		values = append(values, ip.String())
	}
	if len(values) == 0 {
		return "—"
	}
	return strings.Join(values, ", ")
}

func stateBadge(state manager.TunnelState) (string, walk.Color, walk.Color) {
	switch state {
	case manager.TunnelStarted:
		return ktext("Connected", "Подключён"), kGreen, 0x23362b
	case manager.TunnelStarting:
		return ktext("Connecting…", "Подключение…"), kAccent, 0x3b2c25
	case manager.TunnelStopping:
		return ktext("Disconnecting…", "Отключение…"), kMuted, 0x3a3a3a
	case manager.TunnelStopped:
		return ktext("Disconnected", "Отключён"), kMuted, 0x3a3a3a
	default:
		return ktext("Unknown", "Неизвестно"), kMuted, 0x3a3a3a
	}
}

func (p *advancedPage) refreshLog(force bool) {
	if p.log == nil || p.log.model == nil || p.logView == nil {
		return
	}
	items := p.log.model.items
	start := max(0, len(items)-800)
	var text strings.Builder
	for _, item := range items[start:] {
		fmt.Fprintf(&text, "%s  %s\r\n", item.Stamp.Format("15:04:05"), item.Line)
	}
	value := text.String()
	if value == p.lastLog {
		return
	}
	atBottom := p.logAtBottom()
	first := int32(win.SendMessage(p.logView.Handle(), win.EM_GETFIRSTVISIBLELINE, 0, 0))
	p.logView.SetText(value)
	p.lastLog = value
	if force || atBottom {
		end := len(value)
		p.logView.SetTextSelection(end, end)
		win.SendMessage(p.logView.Handle(), win.EM_SCROLLCARET, 0, 0)
	} else if first > 0 {
		win.SendMessage(p.logView.Handle(), win.EM_LINESCROLL, 0, uintptr(first))
	}
}

func (p *advancedPage) logAtBottom() bool {
	if p.logView == nil {
		return true
	}
	lines := int32(win.SendMessage(p.logView.Handle(), win.EM_GETLINECOUNT, 0, 0))
	first := int32(win.SendMessage(p.logView.Handle(), win.EM_GETFIRSTVISIBLELINE, 0, 0))
	lineHeight := p.logView.IntFrom96DPI(16)
	visible := int32(max(1, p.logView.ClientBoundsPixels().Height/max(1, lineHeight)))
	return first+visible >= lines-1
}

func (p *advancedPage) watchLog() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			if p.ctx.Err() == nil {
				p.Synchronize(func() {
					if p.ctx.Err() == nil && p.Visible() && p.section == advancedLog {
						p.refreshLog(false)
					}
				})
			}
		}
	}
}

func (p *advancedPage) copyLog() {
	text := p.logView.Text()
	start, end := p.logView.TextSelection()
	runes := []rune(text)
	if start >= 0 && end > start && end <= len(runes) {
		text = string(runes[start:end])
	}
	if text != "" {
		walk.Clipboard().SetText(text)
	}
}

func (p *advancedPage) saveLog() {
	fd := walk.FileDialog{
		Filter:   l18n.Sprintf("Text Files (*.txt)|*.txt|All Files (*.*)|*.*"),
		FilePath: fmt.Sprintf("deeps-kaskad-log-%s.txt", time.Now().Format("2006-01-02T150405")),
		Title:    l18n.Sprintf("Export log to file"),
	}
	if ok, _ := fd.ShowSave(p.Form()); !ok {
		return
	}
	if fd.FilterIndex == 1 && !strings.HasSuffix(fd.FilePath, ".txt") {
		fd.FilePath += ".txt"
	}
	writeFileWithOverwriteHandling(p.Form(), fd.FilePath, func(file *os.File) error {
		_, err := ringlogger.Global.WriteTo(file)
		return err
	})
}

func (p *advancedPage) Dispose() {
	if p.tunnelChangedCB != nil {
		p.tunnelChangedCB.Unregister()
		p.tunnelChangedCB = nil
	}
	if p.tunnelsChangedCB != nil {
		p.tunnelsChangedCB.Unregister()
		p.tunnelsChangedCB = nil
	}
	p.Composite.Dispose()
}
