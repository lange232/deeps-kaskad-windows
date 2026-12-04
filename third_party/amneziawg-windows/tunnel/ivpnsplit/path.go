package ivpnsplit

import (
	"errors"
	"fmt"
	"strings"
)

// normalizeImagePaths converts application paths to the form the driver
// expects. It also drops duplicate paths (case-insensitively), because
// Windows paths are case-insensitive.
func normalizeImagePaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		normalized, err := normalizeImagePath(path)
		if err != nil {
			return nil, fmt.Errorf("application path %q: %w", path, err)
		}
		key := strings.ToLower(normalized)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, normalized)
	}
	return out, nil
}

// normalizeImagePath converts a DOS or Win32 path into the native
// \??\C:\... form reported by the kernel for running processes.
func normalizeImagePath(path string) (string, error) {
	if path == "" {
		return "", errors.New("path is empty")
	}
	if strings.IndexByte(path, 0) >= 0 {
		return "", errors.New("path contains a NUL byte")
	}

	// The driver and the kernel use backslashes. Accept forward slashes from
	// callers that built paths with slash-based helpers.
	path = strings.ReplaceAll(path, "/", `\`)
	lower := strings.ToLower(path)

	switch {
	case strings.HasPrefix(lower, `\??\unc\`):
		return normalizeUNC(`\??\UNC\`, path[len(`\??\unc\`):])
	case strings.HasPrefix(lower, `\??\`):
		return normalizeDrive(`\??\`, path[len(`\??\`):])
	case strings.HasPrefix(lower, `\\?\unc\`):
		return normalizeUNC(`\??\UNC\`, path[len(`\\?\unc\`):])
	case strings.HasPrefix(lower, `\\?\`):
		return normalizeDrive(`\??\`, path[len(`\\?\`):])
	case strings.HasPrefix(path, `\\`):
		return normalizeUNC(`\??\UNC\`, path[2:])
	default:
		return normalizeDrive(`\??\`, path)
	}
}

func normalizeDrive(prefix, rest string) (string, error) {
	if len(rest) < 3 || !isASCIILetter(rest[0]) || rest[1] != ':' || rest[2] != '\\' {
		return "", errors.New("path is not an absolute drive path")
	}
	volume := strings.ToUpper(rest[:1]) + ":"
	tail, err := cleanComponents(rest[3:], 1)
	if err != nil {
		return "", err
	}
	return prefix + volume + `\` + tail, nil
}

func normalizeUNC(prefix, rest string) (string, error) {
	tail, err := cleanComponents(rest, 3) // server, share, file
	if err != nil {
		return "", err
	}
	return prefix + tail, nil
}

func cleanComponents(rest string, minimum int) (string, error) {
	parts := strings.Split(rest, `\`)
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		switch part {
		case "", ".":
			continue
		case "..":
			if len(out) == 0 {
				return "", errors.New("path escapes its root")
			}
			out = out[:len(out)-1]
		default:
			out = append(out, part)
		}
	}
	if len(out) < minimum {
		return "", errors.New("path is not absolute or does not name a file")
	}
	return strings.Join(out, `\`), nil
}

func isASCIILetter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
