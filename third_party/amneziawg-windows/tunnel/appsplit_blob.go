package tunnel

import "encoding/binary"

const (
	splitHeaderSize  = 16
	splitImageSize   = 16
	splitProcessSize = 32
)

type splitProcess struct {
	pid, parent uint32
	image       []uint16
}

func splitConfigBlob(paths [][]uint16) []byte {
	buf := make([]byte, splitHeaderSize+len(paths)*splitImageSize)
	start := len(buf)
	for i, path := range paths {
		buf = appendSplitImage(buf, splitHeaderSize+i*splitImageSize, start, path)
	}
	binary.LittleEndian.PutUint64(buf, uint64(len(paths)))
	binary.LittleEndian.PutUint64(buf[8:], uint64(len(buf)))
	return buf
}

func splitProcessBlob(procs []splitProcess) []byte {
	buf := make([]byte, splitHeaderSize+len(procs)*splitProcessSize)
	start := len(buf)
	for i, p := range procs {
		at := splitHeaderSize + i*splitProcessSize
		binary.LittleEndian.PutUint64(buf[at:], uint64(p.pid))
		binary.LittleEndian.PutUint64(buf[at+8:], uint64(p.parent))
		buf = appendSplitImage(buf, at+16, start, p.image)
	}
	binary.LittleEndian.PutUint64(buf, uint64(len(procs)))
	binary.LittleEndian.PutUint64(buf[8:], uint64(len(buf)))
	return buf
}

func appendSplitImage(buf []byte, at, start int, path []uint16) []byte {
	if len(path) == 0 {
		return buf
	}
	binary.LittleEndian.PutUint64(buf[at:], uint64(len(buf)-start))
	binary.LittleEndian.PutUint16(buf[at+8:], uint16(len(path)*2))
	for _, c := range path {
		buf = binary.LittleEndian.AppendUint16(buf, c)
	}
	return buf
}
