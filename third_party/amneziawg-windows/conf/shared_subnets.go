package conf

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// The subnet list is stored separately from AllowedIPs: a default route in
// AllowedIPs covers a subnet and therefore cannot preserve which prefixes the
// user enabled on the panel.
const sharedSubnetsPrefix = "# deeps-kaskad-shared-subnets-v1: "
const localSharedSubnetsPrefix = "# deeps-kaskad-local-shared-subnets-v1: "
const MaxAppVPNSharedSubnets = 32

// EffectiveSharedSubnets combines the panel's policy and the local exceptions
// without mutating either list.
func (config *Config) EffectiveSharedSubnets() []string {
	result := append(slices.Clone(config.SharedSubnets), config.LocalSharedSubnets...)
	slices.Sort(result)
	return slices.Compact(result)
}

func NormalizeSharedSubnets(prefixes []string) ([]string, error) {
	if len(prefixes) > 256 {
		return nil, errors.New("too many shared subnet prefixes")
	}
	result := make([]string, 0, len(prefixes))
	for _, raw := range prefixes {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil || prefix.Bits() == 0 {
			return nil, fmt.Errorf("invalid shared subnet prefix %q", raw)
		}
		if !prefix.Addr().Is4() {
			return nil, fmt.Errorf("shared subnets must be IPv4: %q", raw)
		}
		result = append(result, prefix.Masked().String())
	}
	slices.Sort(result)
	return slices.Compact(result), nil
}

func packSharedSubnets(payload, prefix string, prefixes []string) (string, error) {
	normalized, err := NormalizeSharedSubnets(prefixes)
	if err != nil {
		return "", err
	}
	if len(normalized) == 0 {
		return payload, nil
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	if len(data) > maxAppMetadataBytes {
		return "", errors.New("shared subnet metadata is too large")
	}
	return prefix + string(data) + "\n" + payload, nil
}

func unpackSharedSubnets(payload, prefix string) (string, []string, error) {
	if !strings.HasPrefix(payload, prefix) {
		return payload, nil, nil
	}
	header, config, found := strings.Cut(payload, "\n")
	metadata := strings.TrimPrefix(header, prefix)
	if !found || len(metadata) > maxAppMetadataBytes {
		return "", nil, errors.New("invalid shared subnet metadata")
	}
	var prefixes []string
	if err := json.Unmarshal([]byte(metadata), &prefixes); err != nil {
		return "", nil, fmt.Errorf("decode shared subnets: %w", err)
	}
	normalized, err := NormalizeSharedSubnets(prefixes)
	if err != nil {
		return "", nil, err
	}
	return config, normalized, nil
}
