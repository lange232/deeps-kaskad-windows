package uiwails

// trayStatus pairs the icon state with the text shown in the menu and tooltip.
// When a primary tunnel is selected, another connection cannot mask its state.
func trayStatus(token string, primary, failed, otherConnected bool, text func(en, ru string) string) (string, string) {
	if primary && failed {
		token = "error"
	}
	var label string
	switch token {
	case "connected":
		label = text("Connected", "Подключено")
	case "connecting":
		label = text("Connecting…", "Подключение…")
	case "disconnecting":
		label = text("Disconnecting…", "Отключение…")
	case "disconnected":
		label = text("Disconnected", "Отключено")
	case "error":
		label = text("Connection error", "Ошибка соединения")
	default:
		label = text("Status unavailable", "Статус недоступен")
	}
	if primary {
		label = text("Primary tunnel: ", "Основной туннель: ") + label
		if otherConnected && token != "connected" {
			label += text(" · Another tunnel is connected", " · Другой туннель подключён")
		}
	}
	return token, label
}
