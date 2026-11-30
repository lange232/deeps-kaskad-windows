package ui

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"deepskaskad/windows/kaskad"
	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
	"github.com/lxn/walk"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

type appCandidate struct {
	name, path string
	running    bool
	startMenu  bool
}

func appPathKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

func validAppPath(path string) bool {
	return filepath.IsAbs(path) && len(filepath.VolumeName(path)) == 2 &&
		strings.EqualFold(filepath.Ext(path), ".exe") && !strings.ContainsAny(path, "\x00\r\n")
}

// Extract icons only for visible rows and release them immediately: the
// application catalogue can contain hundreds of distinct executables.
func drawPickerAppIcon(dc win.HDC, path string, x, y, size int32) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	var large, small win.HICON
	if count, _, _ := kExtractIconEx.Call(uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1); count == 0 {
		return
	}
	if large != 0 {
		defer kDestroyIcon.Call(uintptr(large))
		kDrawIconEx.Call(uintptr(dc), uintptr(x), uintptr(y), uintptr(large), uintptr(size), uintptr(size), 0, 0, 3)
	}
	if small != 0 {
		defer kDestroyIcon.Call(uintptr(small))
	}
}

// mergeAppCandidates deduplicates by executable, keeping both source labels.
func mergeAppCandidates(candidates []appCandidate, existing []string) []appCandidate {
	seen := make(map[string]int)
	excluded := make(map[string]bool, len(existing))
	for _, path := range existing {
		excluded[appPathKey(path)] = true
	}
	var result []appCandidate
	for _, c := range candidates {
		if !validAppPath(c.path) {
			continue
		}
		c.path = filepath.Clean(c.path)
		key := appPathKey(c.path)
		if excluded[key] {
			continue
		}
		if i, ok := seen[key]; ok {
			result[i].running = result[i].running || c.running
			result[i].startMenu = result[i].startMenu || c.startMenu
			continue
		}
		if strings.TrimSpace(c.name) == "" {
			c.name = strings.TrimSuffix(filepath.Base(c.path), filepath.Ext(c.path))
		}
		seen[key] = len(result)
		result = append(result, c)
	}
	slices.SortStableFunc(result, func(a, b appCandidate) int {
		if a.running != b.running {
			if a.running {
				return -1
			}
			return 1
		}
		if n := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); n != 0 {
			return n
		}
		return strings.Compare(appPathKey(a.path), appPathKey(b.path))
	})
	return result
}

var enumAppWindows = windows.NewLazySystemDLL("user32.dll").NewProc("EnumWindows")
var appWindowTextLength = windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowTextLengthW")
var appWindowsMutex sync.Mutex
var appWindowsResults []appCandidate

var appWindowCallback = windows.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
	if !win.IsWindowVisible(win.HWND(hwnd)) {
		return 1
	}
	if n, _, _ := appWindowTextLength.Call(hwnd); n == 0 {
		return 1
	}
	var pid uint32
	win.GetWindowThreadProcessId(win.HWND(hwnd), &pid)
	if pid == 0 || pid == uint32(os.Getpid()) {
		return 1
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 1
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil && n > 0 && n < uint32(len(buf)) {
		appWindowsResults = append(appWindowsResults, appCandidate{path: windows.UTF16ToString(buf[:n]), running: true})
	}
	return 1
})

func runningAppCandidates() ([]appCandidate, error) {
	appWindowsMutex.Lock()
	defer appWindowsMutex.Unlock()
	appWindowsResults = nil
	ret, _, err := enumAppWindows.Call(appWindowCallback, 0)
	candidates := appWindowsResults
	appWindowsResults = nil
	if ret == 0 {
		return candidates, fmt.Errorf("enumerate application windows: %w", err)
	}
	return candidates, nil
}

var shellLinkClass = windows.GUID{Data1: 0x00021401, Data2: 0, Data3: 0, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
var shellLinkIID = windows.GUID{Data1: 0x000214f9, Data2: 0, Data3: 0, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
var persistFileIID = windows.GUID{Data1: 0x0000010b, Data2: 0, Data3: 0, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}

// comMethod calls a vtable method on an interface created on the current COM thread.
func comMethod(object unsafe.Pointer, index uintptr, args ...uintptr) uintptr {
	table := *(*unsafe.Pointer)(object)
	method := *(*uintptr)(unsafe.Add(table, index*unsafe.Sizeof(uintptr(0))))
	result, _, _ := syscall.SyscallN(method, append([]uintptr{uintptr(object)}, args...)...)
	return result
}

func shortcutExecutable(path string) string {
	var link unsafe.Pointer
	result := win.CoCreateInstance((*win.CLSID)(unsafe.Pointer(&shellLinkClass)), nil, win.CLSCTX_INPROC_SERVER,
		(*win.IID)(unsafe.Pointer(&shellLinkIID)), &link)
	if int32(result) < 0 || link == nil {
		return ""
	}
	defer comMethod(link, 2)
	var persist unsafe.Pointer
	if int32(comMethod(link, 0, uintptr(unsafe.Pointer(&persistFileIID)), uintptr(unsafe.Pointer(&persist)))) < 0 || persist == nil {
		return ""
	}
	defer comMethod(persist, 2)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil || int32(comMethod(persist, 5, uintptr(unsafe.Pointer(name)), 0)) < 0 {
		return ""
	}
	buf := make([]uint16, 32768)
	if int32(comMethod(link, 3, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)) < 0 {
		return ""
	}
	target := windows.UTF16ToString(buf)
	if name, err := windows.UTF16PtrFromString(target); err == nil {
		expanded := make([]uint16, 32768)
		if n, err := windows.ExpandEnvironmentStrings(name, &expanded[0], uint32(len(expanded))); err == nil && n > 0 && n <= uint32(len(expanded)) {
			target = windows.UTF16ToString(expanded)
		}
	}
	if !validAppPath(target) {
		return ""
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return target
}

func startMenuCandidates() ([]appCandidate, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	result := win.CoInitializeEx(nil, 2) // COINIT_APARTMENTTHREADED
	if int32(result) < 0 {
		return nil, fmt.Errorf("initialize shortcut reader: %#x", uint32(result))
	}
	defer win.CoUninitialize()
	var candidates []appCandidate
	var found bool
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Programs, windows.FOLDERID_CommonPrograms} {
		root, err := windows.KnownFolderPath(id, windows.KF_FLAG_DEFAULT)
		if err != nil {
			continue
		}
		found = true
		filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil || entry == nil || entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".lnk") {
				return nil
			}
			if target := shortcutExecutable(path); target != "" {
				candidates = append(candidates, appCandidate{
					name: strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())), path: target, startMenu: true,
				})
			}
			return nil
		})
	}
	if !found {
		return candidates, fmt.Errorf("start menu folders are unavailable")
	}
	return candidates, nil
}

func pickInstalledApps(owner walk.Form, existing []string) ([]string, error) {
	dlg, err := walk.NewDialog(owner)
	if err != nil {
		return nil, err
	}
	defer dlg.Dispose()
	dlg.SetTitle(ktext("Add applications", "Добавить приложения"))
	dlg.SetMinMaxSize(walk.Size{Width: 620, Height: 500}, walk.Size{})
	styleKaskadDialog(dlg)
	b := kaskadUI{}
	b.surface(dlg, kBackground)
	layout := walk.NewVBoxLayout()
	layout.SetMargins(walk.Margins{HNear: 18, VNear: 16, HFar: 18, VFar: 16})
	layout.SetSpacing(8)
	dlg.SetLayout(layout)
	search := b.input(dlg)
	search.SetCueBanner(ktext("Search by name or path", "Поиск по названию или пути"))
	note := b.label(dlg, ktext("Loading applications…", "Загрузка приложений…"), kMuted, 0)
	listFrame := b.frame(dlg, kCard)
	listFrame.SetLayout(walk.NewVBoxLayout())
	listFrame.Layout().SetMargins(walk.Margins{})
	list, err := newCustomRouteList(listFrame, func() {})
	if err != nil {
		return nil, err
	}
	list.appPicker = true
	list.SetMinMaxSize(walk.Size{Height: 240}, walk.Size{})
	footer := b.row(dlg)
	browse := b.button(footer, ktext("Choose file…", "Выбрать файл…"), false, func() {})
	walk.NewHSpacer(footer)
	cancel := b.button(footer, ktext("Cancel", "Отмена"), false, dlg.Cancel)
	selected := make(map[string]bool)
	var candidates, visible []appCandidate
	var chosen []string
	var loading = true
	var loadErr error
	var render func()
	updateNote := func() {
		if loading {
			note.SetText(ktext("Loading applications…", "Загрузка приложений…"))
		} else if loadErr != nil {
			note.SetText(ktext("Some applications could not be listed. You can choose a file.", "Не удалось получить полный список. Можно выбрать файл."))
		} else {
			note.SetText(fmt.Sprintf(ktext("Found: %d · selected: %d", "Найдено: %d · выбрано: %d"), len(visible), len(selected)))
		}
	}
	render = func() {
		query := strings.ToLower(strings.TrimSpace(search.Text()))
		visible = visible[:0]
		var rows []kaskad.NamedRoute
		for _, c := range candidates {
			if query != "" && !strings.Contains(strings.ToLower(c.name), query) && !strings.Contains(strings.ToLower(c.path), query) {
				continue
			}
			source := ktext("Start menu", "Меню «Пуск»")
			if c.running {
				source = ktext("Running", "Запущено")
			}
			visible = append(visible, c)
			rows = append(rows, kaskad.NamedRoute{Name: c.name, Icon: "exe:" + c.path,
				CIDRs: []string{source}, Disabled: !selected[appPathKey(c.path)]})
		}
		list.SetRows(rows)
		updateNote()
	}
	list.onToggle = func() {
		for i, row := range list.rows {
			if i >= len(visible) {
				break
			}
			key := appPathKey(visible[i].path)
			if !row.Disabled {
				selected[key] = true
			} else {
				delete(selected, key)
			}
		}
		updateNote()
	}
	search.TextChanged().Attach(render)
	browse.Clicked().Attach(func() {
		picker := walk.FileDialog{Title: ktext("Choose an executable", "Выберите исполняемый файл"),
			Filter: ktext("Windows applications (*.exe)|*.exe", "Приложения Windows (*.exe)|*.exe")}
		ok, err := picker.ShowOpen(dlg)
		if showError(err, dlg) || !ok {
			return
		}
		path := filepath.Clean(picker.FilePath)
		if !validAppPath(path) {
			showWarningCustom(dlg, ktext("Invalid executable", "Недопустимый файл"), ktext("Choose an .exe on a local drive.", "Выберите файл .exe на локальном диске."))
			return
		}
		key := appPathKey(path)
		for _, item := range existing {
			if appPathKey(item) == key {
				showWarningCustom(dlg, ktext("Already added", "Уже добавлено"), ktext("This application is already in the list.", "Это приложение уже есть в списке."))
				return
			}
		}
		candidates = mergeAppCandidates(append(candidates, appCandidate{path: path}), existing)
		selected[key] = true
		render()
	})
	ok := b.button(footer, ktext("Add selected", "Добавить выбранные"), true, func() {
		if len(existing)+len(selected) > conf.MaxExcludedApps {
			showWarningCustom(dlg, ktext("Too many applications", "Слишком много приложений"),
				fmt.Sprintf(ktext("At most %d applications can be added.", "Можно добавить не более %d приложений."), conf.MaxExcludedApps))
			return
		}
		chosen = make([]string, 0, len(selected))
		for _, c := range candidates {
			if selected[appPathKey(c.path)] {
				chosen = append(chosen, c.path)
			}
		}
		dlg.Accept()
	})
	if b.err != nil {
		return nil, b.err
	}
	browse.SetMinMaxSize(walk.Size{Width: 145, Height: 34}, walk.Size{Width: 145, Height: 34})
	cancel.SetMinMaxSize(walk.Size{Width: 100, Height: 34}, walk.Size{Width: 100, Height: 34})
	ok.SetMinMaxSize(walk.Size{Width: 170, Height: 34}, walk.Size{Width: 170, Height: 34})
	dlg.SetDefaultButton(ok)
	dlg.SetCancelButton(cancel)
	var closed atomic.Bool
	dlg.Disposing().Attach(func() { closed.Store(true) })
	go func() {
		running, runErr := runningAppCandidates()
		menu, menuErr := startMenuCandidates()
		if closed.Load() {
			return
		}
		dlg.Synchronize(func() {
			if closed.Load() {
				return
			}
			candidates = mergeAppCandidates(append(candidates, append(running, menu...)...), existing)
			if runErr != nil || menuErr != nil {
				loadErr = fmt.Errorf("could not enumerate all applications")
			}
			loading = false
			render()
		})
	}()
	if dlg.Run() == walk.DlgCmdOK {
		return chosen, nil
	}
	return nil, nil
}
