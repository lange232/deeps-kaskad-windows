package version

import (
	"strings"
	"testing"
)

func TestTunnelStartupMessage(t *testing.T) {
	want := "Starting DEEPS-KASKAD/" + Number + " ("
	if got := TunnelStartupMessage(); !strings.HasPrefix(got, want) {
		t.Fatalf("tunnel startup message %q, want prefix %q", got, want)
	}
}
