package vpnlink

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const sampleConfig = `[Interface]
PrivateKey = aGVsbG8=
Address = 10.8.1.12/24
DNS = 10.8.1.1
Jc = 4
Jmin = 10
Jmax = 50
S1 = 12
S2 = 12
S3 = 12
S4 = 12
H1 = 1
H2 = 2
H3 = 3
H4 = 4
I1 = <b 0x0102>
HeaderProtectionKey = aGVsbG8=
RandomTrailers = on

[Peer]
PublicKey = d29ybGQ=
AllowedIPs = 0.0.0.0/0
Endpoint = example.org:51820
`

func fixture(t *testing.T, document any) string {
	t.Helper()
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	prefix := make([]byte, 4)
	binary.BigEndian.PutUint32(prefix, uint32(len(data)))
	payload := append(prefix, compressed.Bytes()...)
	return "vpn://" + base64.RawURLEncoding.EncodeToString(payload)
}

func lastConfigJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestParseAmneziaWG(t *testing.T) {
	inner := lastConfigJSON(t, map[string]any{"hostName": "tucana.example.org", "config": sampleConfig})
	for _, kind := range []string{"amneziawg", "awg", "amnezia-awg2"} {
		link := fixture(t, map[string]any{
			"hostName": "outer.example.org",
			"containers": []any{
				map[string]any{"container": "openvpn", "openvpn": map[string]any{}},
				map[string]any{"container": kind, "awg": map[string]any{"hostName": "inner.example.org", "last_config": inner}},
			},
		})
		result, err := Parse(link)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if result.Name != "tucana.example.org" {
			t.Fatalf("%s: name = %q", kind, result.Name)
		}
		if !strings.Contains(result.Config, "[Interface]") || !strings.Contains(result.Config, "I1") {
			t.Fatalf("%s: config not extracted", kind)
		}
	}
}

func TestParsePlainLastConfig(t *testing.T) {
	link := fixture(t, map[string]any{
		"hostName": "plain.example.org",
		"containers": []any{
			map[string]any{"container": "amneziawg", "awg": map[string]any{"last_config": sampleConfig}},
		},
	})
	result, err := Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if result.Name != "plain.example.org" || strings.TrimSpace(result.Config) != strings.TrimSpace(sampleConfig) {
		t.Fatalf("result = %+v", result)
	}
}

func TestParseWithoutAmneziaWG(t *testing.T) {
	link := fixture(t, map[string]any{
		"containers": []any{
			map[string]any{"container": "openvpn"},
			map[string]any{"container": "xray"},
		},
	})
	_, err := Parse(link)
	var failure *Error
	if !errors.As(err, &failure) || failure.Kind != KindNoAmneziaWG {
		t.Fatalf("error = %v", err)
	}
	if got := strings.Join(failure.Protocols, ","); got != "openvpn,xray" {
		t.Fatalf("protocols = %q", got)
	}
}

func TestParseDamagedLink(t *testing.T) {
	for _, link := range []string{"", "vpn://", "https://example.org", "vpn://!!!", "vpn://aGVsbG8="} {
		_, err := Parse(link)
		var failure *Error
		if !errors.As(err, &failure) || failure.Kind != KindFormat {
			t.Fatalf("%q: error = %v", link, err)
		}
	}
}

func TestParseTooLarge(t *testing.T) {
	_, err := Parse("vpn://" + strings.Repeat("A", maxLinkBytes))
	var failure *Error
	if !errors.As(err, &failure) || failure.Kind != KindTooLarge {
		t.Fatalf("error = %v", err)
	}
}

func TestSuggestName(t *testing.T) {
	taken := map[string]bool{"tucana": true, "tucana-2": true}
	tests := []struct {
		raw  string
		want string
	}{
		{"tucana.deffhost.ru", "tucana.deffhost.ru"},
		{"tucana", "tucana-3"},
		{"bad name/with:chars", "bad-name-with-chars"},
		{"CON", "amnezia"},
		{"", "amnezia"},
		{strings.Repeat("a", 40), strings.Repeat("a", 32)},
	}
	for _, tt := range tests {
		if got := SuggestName(tt.raw, func(name string) bool { return taken[name] }); got != tt.want {
			t.Fatalf("SuggestName(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}
