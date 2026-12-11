package syslog

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestSocketsReceiveSamePortAndReleaseIdleConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tcp.Close() }()
	addr := tcp.Addr().String()
	udp, err := net.ListenPacket("udp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = udp.Close() }()
	messages := make(chan string, 8)
	rejections := make(chan string, 8)
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, tcp, udp, 4, make(chan struct{}, 2), func(_ context.Context, p []byte) { messages <- string(p) }, func(_ context.Context, code string) { rejections <- code })
	}()
	for _, proto := range []string{"udp", "tcp"} {
		conn, err := net.DialTimeout(proto, addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		bad, good := "oversize", "\xff\x00ab"
		if proto == "tcp" {
			bad += "\n"
			good = "4 " + good
		}
		if _, err = conn.Write([]byte(bad)); err != nil {
			t.Fatal(err)
		}
		select {
		case <-rejections:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if _, err = conn.Write([]byte(good)); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-messages:
			if got != "\xff\x00ab" {
				t.Fatal(got)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("listener did not release idle TCP connection")
	}
}
