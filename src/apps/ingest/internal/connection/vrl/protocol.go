package vrl

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	protocolVersion = 1
	engineVersion   = "0.38.0"
	maxInput        = 128 * 1024 * 1024
	maxRequest      = ((maxInput+2)/3)*4 + 128*1024
	maxReply        = 8 * 1024 * 1024
	maxBatch        = 16
)

var errFrameSize = errors.New("invalid VRL frame size")

// 每帧由 32 位大端长度和等长 JSON 内容组成。
func readFrame(reader io.Reader, max uint32) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > max {
		return nil, errFrameSize
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func writeFrame(writer io.Writer, payload []byte, max uint32) error {
	if len(payload) == 0 || uint64(len(payload)) > uint64(max) {
		return errFrameSize
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if n, err := writer.Write(header[:]); err != nil {
		return err
	} else if n != len(header) {
		return io.ErrShortWrite
	}
	if n, err := writer.Write(payload); err != nil {
		return err
	} else if n != len(payload) {
		return io.ErrShortWrite
	}
	return nil
}
