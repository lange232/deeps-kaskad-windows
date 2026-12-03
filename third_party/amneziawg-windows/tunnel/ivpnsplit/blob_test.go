package ivpnsplit

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestEncodeImageBlobLayout(t *testing.T) {
	blob, err := encodeImageBlob([]string{`C:\a.exe`, `D:\b.exe`})
	if err != nil {
		t.Fatal(err)
	}
	if len(blob) != 48 {
		t.Fatalf("blob size = %d, want 48", len(blob))
	}
	if got := binary.LittleEndian.Uint32(blob[0:4]); got != 48 {
		t.Fatalf("header total size = %d, want 48", got)
	}
	if got := binary.LittleEndian.Uint32(blob[4:8]); got != 2 {
		t.Fatalf("header string count = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint32(blob[8:12]); got != 8 {
		t.Fatalf("first string length = %d wchar, want 8", got)
	}
	if got := binary.LittleEndian.Uint32(blob[12:16]); got != 8 {
		t.Fatalf("second string length = %d wchar, want 8", got)
	}

	first := []byte{
		'C', 0, ':', 0, '\\', 0, 'a', 0, '.', 0, 'e', 0, 'x', 0, 'e', 0,
	}
	second := []byte{
		'D', 0, ':', 0, '\\', 0, 'b', 0, '.', 0, 'e', 0, 'x', 0, 'e', 0,
	}
	if !bytes.Equal(blob[16:32], first) {
		t.Fatalf("first string = %x, want %x", blob[16:32], first)
	}
	if !bytes.Equal(blob[32:48], second) {
		t.Fatalf("second string = %x, want %x", blob[32:48], second)
	}
}

func TestEncodeImageBlobUsesUTF16CodeUnits(t *testing.T) {
	// The snowman is one wchar; the emoji is a surrogate pair (two wchar).
	blob, err := encodeImageBlob([]string{"C:\\\u2603.exe", "D:\\\U0001F600.exe"})
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(blob[0:4]); got != uint32(len(blob)) {
		t.Fatalf("header total size = %d, want %d", got, len(blob))
	}
	if got := binary.LittleEndian.Uint32(blob[8:12]); got != 8 {
		t.Fatalf("snowman string length = %d wchar, want 8", got)
	}
	if got := binary.LittleEndian.Uint32(blob[12:16]); got != 9 {
		t.Fatalf("emoji string length = %d wchar, want 9", got)
	}

	emoji := []byte{0x3d, 0xd8, 0x00, 0xde} // U+1F600 in UTF-16LE
	if !bytes.Contains(blob, emoji) {
		t.Fatalf("blob does not contain the emoji surrogate pair: %x", blob)
	}
	if blob[len(blob)-1] != 0 || blob[len(blob)-2] != 'e' {
		t.Fatalf("unexpected trailing bytes: %x", blob[len(blob)-4:])
	}
}

func TestEncodeImageBlobEmpty(t *testing.T) {
	blob, err := encodeImageBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(blob) != imageBlobHeaderSize {
		t.Fatalf("blob size = %d, want %d", len(blob), imageBlobHeaderSize)
	}
	if got := binary.LittleEndian.Uint32(blob[0:4]); got != imageBlobHeaderSize {
		t.Fatalf("header total size = %d, want %d", got, imageBlobHeaderSize)
	}
	if got := binary.LittleEndian.Uint32(blob[4:8]); got != 0 {
		t.Fatalf("header string count = %d, want 0", got)
	}
}

func TestEncodeImageBlobRejectsEmptyPath(t *testing.T) {
	if _, err := encodeImageBlob([]string{`C:\a.exe`, ""}); err == nil {
		t.Fatal("empty path was accepted")
	}
}
