//go:build windows

package uiwails

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	wgservices "github.com/amnezia-vpn/amneziawg-windows/v3/services"
	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/ivpnsplit"
	"golang.org/x/sys/windows/registry"
)

// errAdminRequired marks edits that need the elevated client.
var errAdminRequired = errors.New("administrator access is required")

func busyProblem() dashboard.Problem {
	return dashboard.Problem{
		Kind:    dashboard.KindBusy,
		Message: ktext("Wait for the current operation to finish.", "Дождитесь завершения текущей операции."),
	}
}

func errOperationBusy() error {
	return errors.New(busyProblem().Message)
}

func problemOrNil(err error) *dashboard.Problem {
	if err == nil {
		return nil
	}
	problem := localizeProblem(err)
	return &problem
}

// localizeProblem gives every failure a stable kind and a message in the
// interface language, matching the meaning of the native dialogs.
func localizeProblem(err error) dashboard.Problem {
	switch {
	case err == nil:
		return dashboard.Problem{}
	case errors.Is(err, dashboard.ErrRouteName):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("Enter a name for the route.", "Введите название маршрута.")}
	case errors.Is(err, dashboard.ErrRoutePrefixes):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("Enter at least one IP prefix.", "Введите хотя бы один IP-префикс.")}
	case errors.Is(err, dashboard.ErrAppPath):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("Choose an .exe on a local drive.", "Выберите файл .exe на локальном диске.")}
	case errors.Is(err, dashboard.ErrAppDuplicate):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("This application is already in the list.", "Это приложение уже есть в списке.")}
	case errors.Is(err, dashboard.ErrTooManyApps):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("The application list is full.", "Список приложений заполнен.")}
	case errors.Is(err, errAdminRequired):
		return dashboard.Problem{Kind: dashboard.KindAdminRequired,
			Message: ktext("A local profile and administrator access are required.",
				"Нужны локальный профиль и права администратора.")}
	case errors.Is(err, kaskad.ErrNoRoutes):
		return dashboard.Problem{Kind: dashboard.KindInvalid,
			Message: ktext("Select at least one route or the full tunnel.",
				"Выберите хотя бы один маршрут или полный туннель.")}
	case errors.Is(err, manager.ErrProfileIdentity):
		return dashboard.Problem{Kind: dashboard.KindIdentity,
			Message: ktext("The local profile changed. Refresh the account first.",
				"Локальный профиль изменился. Сначала обновите данные аккаунта.")}
	case errors.Is(err, manager.ErrPanelKeyChanged):
		return dashboard.Problem{Kind: dashboard.KindIdentity,
			Message: ktext("The key of a panel profile cannot be changed.",
				"Нельзя заменить ключ профиля, привязанного к панели.")}
	case errors.Is(err, manager.ErrTunnelChanging):
		return dashboard.Problem{Kind: dashboard.KindBusy,
			Message: ktext("Wait for the VPN to finish connecting or disconnecting.",
				"Дождитесь завершения подключения или отключения VPN.")}
	case errors.Is(err, manager.ErrRestartApproval):
		return dashboard.Problem{Kind: dashboard.KindBusy,
			Message: ktext("The VPN connected while editing. Apply again to confirm reconnecting.",
				"VPN подключился во время редактирования. Примените изменения ещё раз и подтвердите переподключение.")}
	case errors.Is(err, manager.ErrAppRoutingActive):
		return dashboard.Problem{Kind: dashboard.KindBusy,
			Message: ktext("Disconnect the VPN before editing application routing.",
				"Отключите VPN, прежде чем менять маршрутизацию приложений.")}
	case errors.Is(err, manager.ErrServiceStopTimeout):
		return dashboard.Problem{Kind: dashboard.KindTunnel,
			Message: ktext("Timed out waiting for the VPN service to stop.",
				"Не удалось дождаться остановки службы VPN.")}
	case (errors.Is(err, wgservices.ErrorAppVPNDriver) && !vpnOnlyAvailable()) ||
		strings.Contains(err.Error(), "VPN-only apps require the signed"):
		return dashboard.Problem{Kind: dashboard.KindDriverMissing,
			Message: ktext("VPN-only app routing needs the signed x64 routing driver.",
				"Для режима «Только выбранные приложения» нужен подписанный драйвер маршрутизации x64.")}
	case errors.Is(err, wgservices.ErrorAppVPNDriver):
		return dashboard.Problem{Kind: dashboard.KindTunnel,
			Message: ktext("Could not activate VPN-only application routing. See the log for details.",
				"Не удалось включить режим «Только выбранные приложения». Подробности в журнале.")}
	case errors.Is(err, wgservices.ErrorSplitTunnelConflict):
		return dashboard.Problem{Kind: dashboard.KindDriverMissing,
			Message: ktext("Application split tunneling is unavailable: another VPN client's driver is installed.",
				"Раздельный туннель недоступен: установлен драйвер другого VPN-клиента.")}
	}

	var httpErr *kaskad.HTTPError
	if errors.As(err, &httpErr) {
		return panelProblem(httpErr)
	}
	if errors.Is(err, kaskad.ErrRequestResultUnknown) {
		return dashboard.Problem{Kind: dashboard.KindPanelUnreachable,
			Message: ktext("The panel connection broke before the result was confirmed. Refresh the state before retrying.",
				"Связь с панелью прервалась до подтверждения результата. Обновите состояние перед повтором.")}
	}
	if strings.Contains(err.Error(), "cannot reach the Kaskad panel") {
		return dashboard.Problem{Kind: dashboard.KindPanelUnreachable,
			Message: ktext("The panel is unreachable. The last known state is kept.",
				"Панель недоступна. Показано последнее известное состояние.")}
	}
	message := err.Error()
	if kRussian() {
		message = localizeErrorText(message)
	}
	return dashboard.Problem{Kind: dashboard.KindTunnel, Message: message}
}

func panelProblem(failure *kaskad.HTTPError) dashboard.Problem {
	problem := dashboard.Problem{Kind: dashboard.KindPanel}
	switch {
	case failure.Status == 401 && failure.Path == "/api/login":
		problem.Message = ktext("Incorrect email or password, or the account is disabled.",
			"Неверная почта или пароль, либо аккаунт отключён.")
	case failure.Status == 401:
		problem.Message = ktext("Session expired or revoked. Sign in again.",
			"Сеанс истёк или отозван. Войдите снова.")
	case failure.Status == 409 && failure.Path == "/api/me/configs":
		problem.Message = ktext("The server could not create a configuration. Check your account's configuration limit.",
			"Сервер не смог создать конфигурацию. Проверьте лимит конфигураций аккаунта.")
	case failure.Status == 429:
		problem.Message = ktext("Too many attempts. Wait five minutes and try again.",
			"Слишком много попыток. Подождите пять минут и повторите.")
	case failure.Status == 503 && failure.Path == "/api/me/presets":
		problem.Message = ktext("The panel's route preset catalogue is not available yet.",
			"Каталог маршрутов панели пока недоступен.")
	case failure.Status == 400 && strings.HasSuffix(failure.Path, "/conf"):
		problem.Message = ktext("The configuration has no internet access or enabled subnets.",
			"У конфигурации нет доступа в интернет или включённых подсетей.")
	default:
		problem.Message = fmt.Sprintf(ktext("Panel request failed: HTTP %d.", "Запрос к панели завершился ошибкой: HTTP %d."),
			failure.Status)
	}
	return problem
}

// localizeErrorText translates the fixed manager messages the dashboard can
// surface through generic errors.
func localizeErrorText(text string) string {
	return strings.NewReplacer(
		"invalid CIDR", "Недопустимый адрес",
		"only IPv4 prefixes are allowed", "Разрешены только IPv4-префиксы",
		"the default route 0.0.0.0/0 is not allowed", "Маршрут 0.0.0.0/0 запрещён",
		"the selected routes cover the whole IPv4 space; use the full tunnel instead",
		"Выбранные маршруты покрывают весь IPv4; используйте полный туннель",
		fmt.Sprintf("more than %d route prefixes", kaskad.MaxRoutePrefixes),
		fmt.Sprintf("Слишком много маршрутов: не больше %d.", kaskad.MaxRoutePrefixes),
		"invalid routes for subnet ", "Недопустимые маршруты в подсети ",
		"invalid subnet prefix ", "Недопустимый префикс подсети ",
		"only one application routing mode may be configured",
		"Можно выбрать только один режим маршрутизации приложений.",
		"expected a local executable path", "Ожидается локальный путь к приложению",
	).Replace(text)
}

var vpnOnlyAvailable = sync.OnceValue(ivpnsplit.DriverInstalled)

// splitTunnelConflict names a split-tunnel driver installed by another VPN
// client, which blocks the application exclusions.
func splitTunnelConflict() string {
	for _, name := range []string{"MullvadVPN", "mullvad-split-tunnel", "AmneziaVPNSplitTunnel", "AmneziaWGAppSplit"} {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+name, registry.QUERY_VALUE)
		if err == nil {
			key.Close()
			return name
		}
	}
	return ""
}

func splitTunnelConflictProblem(name string) dashboard.Problem {
	return dashboard.Problem{Kind: dashboard.KindDriverMissing,
		Message: fmt.Sprintf(ktext("Split tunneling is unavailable: another VPN client's driver is installed (%s).",
			"Раздельный туннель недоступен: установлен драйвер другого VPN-клиента (%s)."), name)}
}
