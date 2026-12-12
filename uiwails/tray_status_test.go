package uiwails

import "testing"

func TestTrayStatusWithAnotherConnectedTunnel(t *testing.T) {
	for _, tt := range []struct {
		name, state string
		failed      bool
		wantIcon    string
		wantEN      string
		wantRU      string
	}{
		{
			name: "primary failed", state: "disconnected", failed: true, wantIcon: "error",
			wantEN: "Primary tunnel: Connection error · Another tunnel is connected",
			wantRU: "Основной туннель: Ошибка соединения · Другой туннель подключён",
		},
		{
			name: "primary reconnecting", state: "connecting", wantIcon: "connecting",
			wantEN: "Primary tunnel: Connecting… · Another tunnel is connected",
			wantRU: "Основной туннель: Подключение… · Другой туннель подключён",
		},
		{
			name: "primary recovered", state: "connected", wantIcon: "connected",
			wantEN: "Primary tunnel: Connected", wantRU: "Основной туннель: Подключено",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			icon, en := trayStatus(tt.state, true, tt.failed, true, func(en, _ string) string { return en })
			_, ru := trayStatus(tt.state, true, tt.failed, true, func(_, ru string) string { return ru })
			if icon != tt.wantIcon || en != tt.wantEN || ru != tt.wantRU {
				t.Fatalf("got %q, %q, %q; want %q, %q, %q", icon, en, ru, tt.wantIcon, tt.wantEN, tt.wantRU)
			}
		})
	}
}
