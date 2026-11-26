package tunnel

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestSplitConfigBlob(t *testing.T) {
	b := splitConfigBlob([][]uint16{{'a', 0x2603}, {'b'}})
	if len(b) != 54 || binary.LittleEndian.Uint64(b) != 2 || binary.LittleEndian.Uint64(b[8:]) != 54 {
		t.Fatalf("unexpected header: %x", b)
	}
	if binary.LittleEndian.Uint64(b[16:]) != 0 || binary.LittleEndian.Uint16(b[24:]) != 4 ||
		binary.LittleEndian.Uint64(b[32:]) != 4 || binary.LittleEndian.Uint16(b[40:]) != 2 {
		t.Fatalf("unexpected entries: %x", b)
	}
	if !bytes.Equal(b[48:], []byte{0x61, 0, 3, 0x26, 0x62, 0}) {
		t.Fatalf("unexpected image bytes: %x", b[48:])
	}
}

func TestSplitProcessBlob(t *testing.T) {
	b := splitProcessBlob([]splitProcess{{pid: 100, image: []uint16{'a'}}, {pid: 200, parent: 100}})
	if len(b) != 82 || binary.LittleEndian.Uint64(b) != 2 || binary.LittleEndian.Uint64(b[8:]) != 82 {
		t.Fatalf("unexpected header: %x", b)
	}
	if binary.LittleEndian.Uint64(b[16:]) != 100 || binary.LittleEndian.Uint16(b[40:]) != 2 ||
		binary.LittleEndian.Uint64(b[48:]) != 200 || binary.LittleEndian.Uint64(b[56:]) != 100 ||
		binary.LittleEndian.Uint16(b[72:]) != 0 || !bytes.Equal(b[80:], []byte{'a', 0}) {
		t.Fatalf("unexpected process snapshot: %x", b)
	}
}
