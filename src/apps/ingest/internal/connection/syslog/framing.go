// Package syslog 负责 UDP 数据报和 RFC 6587 TCP 分帧，保留设备报文的原始字节。
package syslog

import (
	"bufio"
	"errors"
	"io"
)

var errInvalidFrame = errors.New("invalid Syslog framing")
var errOversized = errors.New("syslog frame exceeds byte limit")

func readFrame(reader *bufio.Reader, limit int) ([]byte, error) {
	first, err := reader.Peek(1)
	if err != nil {
		return nil, err
	}
	if first[0] >= '0' && first[0] <= '9' {
		var length int64
		for digits := 0; ; digits++ {
			b, err := reader.ReadByte()
			if err != nil {
				return nil, err
			}
			if b == ' ' {
				break
			}
			if digits == 10 || b < '0' || b > '9' {
				return nil, errInvalidFrame
			}
			length = length*10 + int64(b-'0')
		}
		if length == 0 {
			return nil, errInvalidFrame
		}
		if length > int64(limit) {
			if _, err := io.CopyN(io.Discard, reader, length); err != nil {
				return nil, err
			}
			return nil, errOversized
		}
		data := make([]byte, int(length))
		_, err := io.ReadFull(reader, data)
		return data, err
	}
	var data []byte
	exceeded := false
	for {
		part, err := reader.ReadSlice('\n')
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
		if err == nil {
			part = part[:len(part)-1]
		}
		if !exceeded {
			if len(part) > limit+1-len(data) {
				exceeded = true
				data = nil
			} else {
				data = append(data, part...)
			}
		}
		if err != nil {
			continue
		}
		if len(data) > 0 && data[len(data)-1] == '\r' {
			data = data[:len(data)-1]
		}
		if exceeded || len(data) > limit {
			return nil, errOversized
		}
		return data, nil
	}
}
