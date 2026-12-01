/* SPDX-License-Identifier: MIT
 *
 * Copyright (C) 2019-2022 WireGuard LLC. All Rights Reserved.
 */

package ui

import (
	"log"
	"time"
	"unsafe"

	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"

	"deepskaskad/windows/l18n"
	"deepskaskad/windows/manager"
)

type ManageTunnelsWindow struct {
	walk.FormBase

	tabs                           *walk.TabWidget
	tunnelsPage                    *TunnelsPage
	logPage                        *LogPage
	kaskadPage                     *kaskadPage
	advanced                       *advancedPage
	advancedMenu                   *walk.Composite
	advancedExpanded               bool
	sidebarTunnels                 map[string]*walk.PushButton
	sidebarOrder                   []string
	sidebarJournal                 *walk.PushButton
	sidebarTestDriver              *walk.PushButton
	nav                            [3]*walk.PushButton
	sidebar, accountPanel, content *walk.Composite
	navPanel                       *walk.ScrollView
	accountLabel, accountExpiry    *walk.TextLabel
	accountSignIn                  *walk.PushButton

	tunnelChangedCB *manager.TunnelChangeCallback
}

const (
	manageWindowWindowClass = "DEEPS KASKAD UI - Manage Tunnels"
	raiseMsg                = win.WM_USER + 0x3510
	aboutWireGuardCmd       = 0x37
)

var taskbarButtonCreatedMsg uint32

// Register the window class before any walk window can be created. Walk runs
// these callbacks only once, when its first window is initialized; doing this
// from init avoids depending on the order in which the UI happens to build its
// first window.
func init() {
	walk.AppendToWalkInit(func() {
		walk.MustRegisterWindowClass(manageWindowWindowClass)
		taskbarButtonCreatedMsg = win.RegisterWindowMessage(windows.StringToUTF16Ptr("TaskbarButtonCreated"))
	})
}

func NewManageTunnelsWindow() (*ManageTunnelsWindow, error) {
	mtw, err := newKaskadShell()
	if err != nil {
		return nil, err
	}
	log.Printf("Native UI: shell is ready")
	var disposables walk.Disposables
	defer disposables.Treat()
	disposables.Add(mtw)
	mtw.kaskadPage.loadSettings()
	log.Printf("Native UI: settings are loaded")

	if mtw.tunnelsPage, err = NewTunnelsPage(); err != nil {
		return nil, err
	}
	mtw.tabs.Pages().Add(mtw.tunnelsPage.TabPage)
	log.Printf("Native UI: tunnels page is ready")
	if mtw.logPage, err = NewLogPage(); err != nil {
		return nil, err
	}
	mtw.tabs.Pages().Add(mtw.logPage.TabPage)
	if mtw.advanced, err = newAdvancedPage(mtw.content, mtw.tunnelsPage, mtw.logPage); err != nil {
		return nil, err
	}
	log.Printf("Native UI: advanced page is ready")
	mtw.advanced.onTunnelsChanged = func() {
		mtw.kaskadPage.refreshMainTunnel()
		mtw.refreshSidebar()
	}
	mtw.advanced.ownTunnel = mtw.kaskadPage.panelTunnelName
	mtw.advanced.primaryTunnel = mtw.kaskadPage.primaryTunnelName
	mtw.advanced.onMakePrimary = func(name string, panel bool) {
		if panel {
			mtw.kaskadPage.selectMainTunnel(mainTunnelPanel, "")
		} else {
			mtw.kaskadPage.selectMainTunnel(mainTunnelLocal, name)
		}
		mtw.kaskadPage.updateTitle()
		mtw.showKaskad(false)
	}
	mtw.tabs.SetVisible(false)
	mtw.advanced.SetVisible(false)
	mtw.showKaskad(false)
	mtw.refreshSidebar()
	log.Printf("Native UI: sidebar is ready")
	mtw.tunnelChangedCB = manager.IPCClientRegisterTunnelChange(mtw.onTunnelChange)
	globalState, _ := manager.IPCClientGlobalState()
	log.Printf("Native UI: global state is ready")
	mtw.onTunnelChange(nil, manager.TunnelUnknown, globalState, nil)
	disposables.Spare()
	if mtw.kaskadPage.client != nil {
		mtw.kaskadPage.refreshAccountQuiet()
	}
	return mtw, nil
}

func newKaskadShell() (*ManageTunnelsWindow, error) {
	var err error
	var disposables walk.Disposables
	defer disposables.Treat()

	font, err := walk.NewFont("Segoe UI", 9, 0)
	if err != nil {
		return nil, err
	}

	mtw := new(ManageTunnelsWindow)
	mtw.SetName("DEEPS KASKAD")

	log.Printf("Native UI: creating the main window")
	err = walk.InitWindow(mtw, nil, manageWindowWindowClass, win.WS_OVERLAPPEDWINDOW, win.WS_EX_CONTROLPARENT)
	if err != nil {
		log.Printf("Native UI: main window creation failed: %v", err)
		return nil, err
	}
	log.Printf("Native UI: main window created")
	disposables.Add(mtw)
	win.ChangeWindowMessageFilterEx(mtw.Handle(), raiseMsg, win.MSGFLT_ALLOW, nil)
	mtw.SetPersistent(true)

	if icon, err := walk.NewIconFromResourceIdWithSize(6, walk.Size{Width: 32, Height: 32}); err == nil {
		mtw.SetIcon(icon)
		mtw.Disposing().Attach(icon.Dispose)
	}
	mtw.SetTitle(kaskadBrand)
	enableKaskadTitleBar(mtw)
	mtw.SetFont(font)
	mtw.SetSize(walk.Size{820, 540})
	mtw.SetMinMaxSize(walk.Size{760, 540}, walk.Size{})
	mtw.SetLayout(newKaskadLayout(kShell))
	mtw.Closing().Attach(func(canceled *bool, reason walk.CloseReason) {
		// "Close to tray" instead of exiting application
		*canceled = true
		if !noTrayAvailable {
			mtw.Hide()
		} else {
			win.ShowWindow(mtw.Handle(), win.SW_MINIMIZE)
		}
	})
	mtw.VisibleChanged().Attach(func() {
		if mtw.Visible() {
			win.SetForegroundWindow(mtw.Handle())
			win.BringWindowToTop(mtw.Handle())
			if mtw.advanced != nil && mtw.advanced.Visible() {
				mtw.advanced.onVisible()
			}
		}
	})

	b := kaskadUI{}
	b.surface(mtw, kSurface)
	mtw.sidebar = b.frame(mtw, kBackground)
	mtw.navPanel = b.scroll(mtw.sidebar, kBackground)
	mtw.nav[0] = b.button(mtw.navPanel, ktext("This PC", "Этот ПК"), false, func() { mtw.showKaskad(false) })
	mtw.nav[1] = b.button(mtw.navPanel, ktext("Devices", "Устройства"), false, func() { mtw.showKaskad(true) })
	mtw.nav[2] = b.button(mtw.navPanel, ktext("Advanced   ▾", "Дополнительно   ▾"), false, mtw.toggleAdvanced)
	mtw.advancedMenu = b.column(mtw.navPanel, 0, kBackground)
	if b.err == nil {
		mtw.advancedMenu.Layout().SetMargins(walk.Margins{})
		mtw.advancedMenu.SetVisible(false)
	}
	mtw.sidebarTunnels = make(map[string]*walk.PushButton)
	mtw.accountPanel = b.column(mtw.sidebar, 12, kBackground)
	if b.err == nil {
		mtw.accountPanel.Layout().SetMargins(walk.Margins{HNear: 12, VNear: 8, HFar: 12, VFar: 8})
		mtw.accountPanel.Layout().SetSpacing(2)
	}
	b.label(mtw.accountPanel, ktext("ACCOUNT", "АККАУНТ"), kAccent, 9)
	mtw.accountLabel = b.textLabel(mtw.accountPanel, "", kMuted, 0, win.SS_ENDELLIPSIS|win.SS_NOPREFIX)
	mtw.accountExpiry = b.label(mtw.accountPanel, "", kMuted, 0)
	mtw.accountSignIn = b.button(mtw.accountPanel, ktext("Sign in to the panel", "Войти в панель"), false, func() {
		mtw.kaskadPage.selectMainTunnel(mainTunnelPanel, "")
		if mtw.kaskadPage.panelMode() {
			mtw.showKaskad(false)
		}
	})
	if b.err == nil {
		mtw.accountSignIn.SetMinMaxSize(walk.Size{Height: 26}, walk.Size{Height: 26})
	}
	mtw.content = b.frame(mtw, kSurface)
	if b.err != nil {
		return nil, b.err
	}
	mtw.sidebar.SetLayout(newKaskadLayout(kSidebar))
	mtw.content.SetLayout(newKaskadLayout(kContent))
	if mtw.kaskadPage, err = newKaskadPage(mtw.content); err != nil {
		return nil, err
	}
	mtw.kaskadPage.renderAccount = mtw.renderAccount
	mtw.kaskadPage.renderTitle = func(name string) {
		if mtw.nav[0] != nil {
			mtw.nav[0].SetText(name)
		}
		mtw.refreshSidebar()
	}
	mainTunnelButton := mtw.nav[0]
	mainTunnelHandle := mainTunnelButton.Handle()
	mainTunnelButton.Disposing().Attach(func() { delete(sidebarTunnelStates, mainTunnelHandle) })
	mtw.kaskadPage.renderTunnelState = func(state manager.TunnelState, available bool) {
		if available {
			updateSidebarTunnelState(mainTunnelButton, state)
		} else if _, shown := sidebarTunnelStates[mainTunnelHandle]; shown {
			delete(sidebarTunnelStates, mainTunnelHandle)
			mainTunnelButton.Invalidate()
		}
	}
	mtw.kaskadPage.updateTitle()
	if mtw.tabs, err = walk.NewTabWidget(mtw.content); err != nil {
		return nil, err
	}

	mtw.showKaskad(false)

	systemMenu := win.GetSystemMenu(mtw.Handle(), false)
	if systemMenu != 0 {
		win.InsertMenuItem(systemMenu, 0, true, &win.MENUITEMINFO{
			CbSize:     uint32(unsafe.Sizeof(win.MENUITEMINFO{})),
			FMask:      win.MIIM_ID | win.MIIM_STRING | win.MIIM_FTYPE,
			FType:      win.MIIM_STRING,
			DwTypeData: windows.StringToUTF16Ptr(ktext("&About DEEPS KASKAD…", "&О DEEPS KASKAD…")),
			WID:        uint32(aboutWireGuardCmd),
		})
		win.InsertMenuItem(systemMenu, 1, true, &win.MENUITEMINFO{
			CbSize: uint32(unsafe.Sizeof(win.MENUITEMINFO{})),
			FMask:  win.MIIM_TYPE,
			FType:  win.MFT_SEPARATOR,
		})
	}

	disposables.Spare()
	return mtw, nil
}

func (mtw *ManageTunnelsWindow) renderAccount(email, server string, expiresAt int64) {
	signedIn := email != ""
	panel := mtw.kaskadPage.panelMode()
	mtw.nav[1].SetEnabled(panel && signedIn)
	text := ktext("Session expiry unknown", "Срок сеанса неизвестен")
	if expiresAt > 0 {
		text = ktext("Session until ", "Сеанс до ") + time.Unix(expiresAt, 0).Format("02.01 15:04")
	}
	tip := email
	if signedIn {
		if server != "" {
			tip += "\n" + server
		}
		tip += "\n" + sessionExpiryText(expiresAt)
	} else {
		email = ktext("Not signed in", "Вход не выполнен")
	}
	mtw.accountLabel.SetText(email)
	mtw.accountLabel.SetToolTipText(tip)
	mtw.accountLabel.SetVisible(signedIn)
	mtw.accountSignIn.SetVisible(!signedIn)
	mtw.accountSignIn.SetEnabled(!panel && !mtw.kaskadPage.busy && !mtw.kaskadPage.localBusy)
	mtw.accountExpiry.SetText(text)
	mtw.accountExpiry.SetVisible(signedIn)
	kLabelColor(mtw.accountExpiry, sessionExpiryColor(expiresAt))
	mtw.accountExpiry.SetToolTipText(tip)
}

func (mtw *ManageTunnelsWindow) showKaskad(devices bool) {
	view := kaskadViewHome
	if devices && mtw.kaskadPage.panelMode() && mtw.kaskadPage.client != nil {
		view = kaskadViewDevices
	}
	mtw.showKaskadView(view)
}

func (mtw *ManageTunnelsWindow) showKaskadView(view int) {
	mtw.tabs.SetVisible(false)
	if mtw.advanced != nil {
		mtw.advanced.SetVisible(false)
	}
	mtw.kaskadPage.SetVisible(true)
	mtw.kaskadPage.showDashboard(view)
	index := view
	if view == kaskadViewDevices {
		index = 1
	}
	mtw.selectNavigation(index)
}

func (mtw *ManageTunnelsWindow) toggleAdvanced() {
	switch {
	case !mtw.advancedExpanded:
		mtw.advancedExpanded = true
		mtw.advancedMenu.SetVisible(true)
		mtw.showAdvanced(advancedTunnels)
	case mtw.advanced.Visible():
		mtw.advancedExpanded = false
		mtw.advancedMenu.SetVisible(false)
	default:
		mtw.showAdvanced(advancedTunnels)
	}
}

func (mtw *ManageTunnelsWindow) showAdvanced(section int) {
	mtw.advancedExpanded = true
	mtw.advancedMenu.SetVisible(true)
	mtw.kaskadPage.SetVisible(false)
	mtw.tabs.SetVisible(false)
	mtw.advanced.SetVisible(true)
	mtw.advanced.show(section)
	mtw.selectNavigation(2)
	mtw.refreshSidebar()
}

func (mtw *ManageTunnelsWindow) showAdvancedTunnel(name string) {
	mtw.advancedExpanded = true
	mtw.advancedMenu.SetVisible(true)
	mtw.kaskadPage.SetVisible(false)
	mtw.tabs.SetVisible(false)
	mtw.advanced.SetVisible(true)
	mtw.advanced.showTunnel(name)
	mtw.selectNavigation(2)
	mtw.refreshSidebar()
}

func (mtw *ManageTunnelsWindow) refreshSidebar() {
	if mtw.advancedMenu == nil || mtw.advanced == nil {
		return
	}
	rows := mtw.advanced.sidebarTunnels()
	names := make([]string, len(rows))
	for i := range rows {
		names[i] = rows[i].Name
	}
	if mtw.sidebarJournal == nil || !sameSidebarOrder(mtw.sidebarOrder, names) {
		mtw.rebuildSidebar(rows)
	} else {
		for _, row := range rows {
			if button := mtw.sidebarTunnels[row.Name]; button != nil {
				updateSidebarTunnelState(button, row.State)
			}
		}
	}
	current := mtw.advanced.selectedName()
	for name, button := range mtw.sidebarTunnels {
		markSidebarTunnel(button, mtw.advanced.section == advancedTunnels && name == current)
	}
	if mtw.sidebarJournal != nil {
		markKaskadNavigation(mtw.sidebarJournal, mtw.advanced.section == advancedLog)
	}
	if mtw.sidebarTestDriver != nil {
		markKaskadNavigation(mtw.sidebarTestDriver, mtw.advanced.section == advancedTestDriver)
	}
	mtw.advancedMenu.SetVisible(mtw.advancedExpanded)
}

func sameSidebarOrder(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (mtw *ManageTunnelsWindow) rebuildSidebar(rows []sidebarTunnelRow) {
	mtw.advancedMenu.SetSuspended(true)
	// Children().Clear only detaches widgets; without Dispose the old buttons
	// become visible top-level windows and appear in the taskbar.
	for mtw.advancedMenu.Children().Len() > 0 {
		children := mtw.advancedMenu.Children()
		children.At(children.Len() - 1).Dispose()
	}
	mtw.sidebarTunnels = make(map[string]*walk.PushButton, len(rows))
	mtw.sidebarOrder = mtw.sidebarOrder[:0]
	for _, row := range rows {
		name := row.Name
		button, err := kaskadButton(mtw.advancedMenu, name, func() { mtw.showAdvancedTunnel(name) })
		if err != nil {
			continue
		}
		button.SetMinMaxSize(walk.Size{Width: 166, Height: 30}, walk.Size{Width: 166, Height: 30})
		styleSidebarTunnel(button, row.State)
		mtw.sidebarTunnels[name] = button
		mtw.sidebarOrder = append(mtw.sidebarOrder, name)
	}
	separator, err := walk.NewComposite(mtw.advancedMenu)
	if err == nil {
		separator.SetMinMaxSize(walk.Size{Height: 1}, walk.Size{Height: 1})
		b := kaskadUI{}
		b.surface(separator, kCardStroke)
	}
	journal, err := kaskadButton(mtw.advancedMenu, ktext("Log", "Журнал"), func() { mtw.showAdvanced(advancedLog) })
	if err == nil {
		journal.SetMinMaxSize(walk.Size{Width: 166, Height: 30}, walk.Size{Width: 166, Height: 30})
		styleKaskadButtonMode(mtw.advancedMenu, journal, 2)
	}
	mtw.sidebarJournal = journal
	driver, err := kaskadButton(mtw.advancedMenu, ktext("Test driver", "Тестовый драйвер"), func() { mtw.showAdvanced(advancedTestDriver) })
	if err == nil {
		driver.SetMinMaxSize(walk.Size{Width: 166, Height: 30}, walk.Size{Width: 166, Height: 30})
		styleKaskadButtonMode(mtw.advancedMenu, driver, 2)
	}
	mtw.sidebarTestDriver = driver
	mtw.advancedMenu.SetSuspended(false)
}

func (mtw *ManageTunnelsWindow) selectNavigation(index int) {
	if kHighContrast() {
		return
	}
	for i, button := range mtw.nav {
		markKaskadNavigation(button, i == index)
	}
}

func (mtw *ManageTunnelsWindow) Dispose() {
	if mtw.tunnelChangedCB != nil {
		mtw.tunnelChangedCB.Unregister()
		mtw.tunnelChangedCB = nil
	}
	mtw.FormBase.Dispose()
}

func (mtw *ManageTunnelsWindow) updateProgressIndicator(globalState manager.TunnelState) {
	pi := mtw.ProgressIndicator()
	if pi == nil {
		return
	}
	switch globalState {
	case manager.TunnelStopping, manager.TunnelStarting:
		pi.SetState(walk.PIIndeterminate)
	default:
		pi.SetState(walk.PINoProgress)
	}
	if icon, err := iconForState(globalState, 16); err == nil {
		if globalState == manager.TunnelStopped {
			icon = nil
		}
		pi.SetOverlayIcon(icon, textForState(globalState, false))
	}
}

func (mtw *ManageTunnelsWindow) onTunnelChange(tunnel *manager.Tunnel, state, globalState manager.TunnelState, err error) {
	mtw.Synchronize(func() {
		mtw.updateProgressIndicator(globalState)
		mtw.kaskadPage.localChanged(tunnel, state)
		if mtw.advanced != nil && mtw.advanced.Visible() {
			mtw.advanced.refreshTunnels()
		}

		if err != nil && mtw.Visible() {
			errMsg := tunnelErrorText(err)
			if len(errMsg) > 0 && errMsg[len(errMsg)-1] != '.' {
				errMsg += "."
			}
			showWarningCustom(mtw, l18n.Sprintf("Tunnel Error"), l18n.Sprintf("%s\n\nPlease consult the log for more information.", errMsg))
		}
	})
}

func (mtw *ManageTunnelsWindow) WndProc(hwnd win.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case win.WM_QUERYENDSESSION:
		if lParam == win.ENDSESSION_CLOSEAPP {
			return win.TRUE
		}
	case win.WM_ENDSESSION:
		if lParam == win.ENDSESSION_CLOSEAPP && wParam == 1 {
			walk.App().Exit(198)
		}
	case win.WM_SYSCOMMAND:
		if wParam == aboutWireGuardCmd {
			onAbout(mtw)
			return 0
		}
	case raiseMsg:
		if mtw.tunnelsPage == nil || mtw.advanced == nil {
			mtw.Synchronize(func() {
				mtw.SendMessage(msg, wParam, lParam)
			})
			return 0
		}
		if !mtw.Visible() {
			mtw.showKaskad(false)
		}
		raise(mtw.Handle())
		return 0
	case taskbarButtonCreatedMsg:
		ret := mtw.FormBase.WndProc(hwnd, msg, wParam, lParam)
		if mtw.tunnelChangedCB == nil {
			return ret
		}
		go func() {
			globalState, err := manager.IPCClientGlobalState()
			if err == nil {
				mtw.Synchronize(func() {
					mtw.updateProgressIndicator(globalState)
				})
			}
		}()
		return ret
	}

	return mtw.FormBase.WndProc(hwnd, msg, wParam, lParam)
}
