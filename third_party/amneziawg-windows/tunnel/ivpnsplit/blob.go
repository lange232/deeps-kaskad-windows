package ivpnsplit

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"unicode/utf16"
)

const imageBlobHeaderSize = 8

// encodeImageBlob builds the image list buffer accepted by ioctlSetImages:
//
//	DWORD total size in bytes
//	DWORD number of strings
//	DWORD length of each string in UTF-16 code units
//	the strings as UTF-16 little-endian code units, without NUL terminators
//
// Paths are expected to be in driver form already; call normalizeImagePaths
// first when accepting user input.
func encodeImageBlob(paths []string) ([]byte, error) {
	if len(paths) == 0 {
		// The driver rejects a list shorter than its header plus one
		// character, and refuses to start splitting without applications.
		return nil, errors.New("at least one application is required")
	}
	if uint64(len(paths)) > math.MaxUint32 {
		return nil, errors.New("too many application paths")
	}
	units := make([][]uint16, len(paths))
	total := uint64(imageBlobHeaderSize) + uint64(len(paths))*4
	for i, path := range paths {
		if path == "" {
			return nil, fmt.Errorf("application path %d is empty", i)
		}
		encoded := utf16.Encode([]rune(path))
		total += uint64(len(encoded)) * 2
		units[i] = encoded
	}
	if total > math.MaxUint32 {
		return nil, errors.New("application list is too large")
	}

	buf := make([]byte, int(total))
	binary.LittleEndian.PutUint32(buf[0:4], uint32(total))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(units)))

	offset := imageBlobHeaderSize
	for _, encoded := range units {
		binary.LittleEndian.PutUint32(buf[offset:offset+4], uint32(len(encoded)))
		offset += 4
	}
	for _, encoded := range units {
		for _, unit := range encoded {
			binary.LittleEndian.PutUint16(buf[offset:offset+2], unit)
			offset += 2
		}
	}
	if offset != len(buf) {
		return nil, errors.New("internal error: image list size mismatch")
	}
	return buf, nil
}
