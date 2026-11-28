package kaskad

import (
	"net/url"
	"strings"
)

// PanelLabel is the short panel name used for the local tunnel: "omega" for
// https://omega.example.org. A readable name is friendlier than a hash in the
// tunnel list.
func PanelLabel(server string) string {
	parsed, err := url.Parse(server)
	if err != nil {
		return "Kaskad"
	}
	label := strings.ToLower(strings.Split(parsed.Hostname(), ".")[0])
	var b strings.Builder
	for _, r := range label {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-.")
	if name == "" {
		return "Kaskad"
	}
	if len(name) > 24 {
		name = name[:24]
	}
	return name
}
