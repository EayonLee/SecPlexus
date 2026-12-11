package syslog

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestReadFrame(t *testing.T) {
	for _, test := range []struct {
		wire string
		want [][]byte
	}{
		{"3 a\nb2 ok", [][]byte{[]byte("a\nb"), []byte("ok")}},
		{"abcd\r\nx\n", [][]byte{[]byte("abcd"), []byte("x")}},
		{"4 \xffa\x00b", [][]byte{{255, 'a', 0, 'b'}}},
	} {
		reader := bufio.NewReader(bytes.NewBufferString(test.wire))
		for _, want := range test.want {
			got, err := readFrame(reader, 4)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("%q: got %x %v", test.wire, got, err)
			}
		}
		if _, err := readFrame(reader, 4); !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
	}
	for _, wire := range []string{"8 too-long2 ok", "way-too-long\r\nok\n"} {
		reader := bufio.NewReader(bytes.NewBufferString(wire))
		if _, err := readFrame(reader, 4); !errors.Is(err, errOversized) {
			t.Fatal(err)
		}
		if got, err := readFrame(reader, 4); err != nil || string(got) != "ok" {
			t.Fatal(got, err)
		}
	}
	for _, wire := range []string{"0 ", "12345678901 ", "1x "} {
		if _, err := readFrame(bufio.NewReader(bytes.NewBufferString(wire)), 4); !errors.Is(err, errInvalidFrame) {
			t.Fatal(wire, err)
		}
	}
}
