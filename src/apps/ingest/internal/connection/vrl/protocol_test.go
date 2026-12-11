package vrl

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	var transport bytes.Buffer
	want := []byte(`{"class_uid":4002,"id":9007199254740993}`)
	if err := writeFrame(&transport, want, 1024); err != nil {
		t.Fatal(err)
	}
	got, err := readFrame(&transport, 1024)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("read frame = %q, %v", got, err)
	}
}

func TestRejectFrameSizeBeforeReadingBody(t *testing.T) {
	for _, header := range [][]byte{{0, 0, 0, 0}, {0, 0, 4, 1}} {
		if _, err := readFrame(bytes.NewReader(header), 1024); !errors.Is(err, errFrameSize) {
			t.Errorf("invalid frame size = %v", err)
		}
	}
	if _, err := readFrame(bytes.NewReader([]byte{0, 0, 0, 2, 'x'}), 1024); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("truncated frame = %v", err)
	}
}
