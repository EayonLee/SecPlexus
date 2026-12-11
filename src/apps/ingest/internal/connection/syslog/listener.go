package syslog

import (
	"bufio"
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

// Listen 在同一端口接收 TCP 与 UDP。slots 限制全进程的并发 TCP 连接数。
// 回调同步消费报文；调用方若异步保存 UDP 内容，须先复制字节。
func Listen(ctx context.Context, address string, limit int, slots chan struct{}, accept func(context.Context, []byte), reject func(context.Context, string)) error {
	var network net.ListenConfig
	tcp, err := network.Listen(ctx, "tcp", address)
	if err != nil {
		return err
	}
	defer func() { _ = tcp.Close() }()
	udp, err := network.ListenPacket(ctx, "udp", tcp.Addr().String())
	if err != nil {
		return err
	}
	defer func() { _ = udp.Close() }()
	return serve(ctx, tcp, udp, limit, slots, accept, reject)
}

func serve(ctx context.Context, tcp net.Listener, udp net.PacketConn, limit int, slots chan struct{}, accept func(context.Context, []byte), reject func(context.Context, string)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	group, ctx := errgroup.WithContext(ctx)
	stop := context.AfterFunc(ctx, func() { _ = tcp.Close(); _ = udp.Close() })
	defer stop()
	group.Go(func() error {
		buf := make([]byte, 65536)
		for {
			n, _, err := udp.ReadFrom(buf)
			if err != nil {
				return err
			}
			if n > limit {
				reject(ctx, "message_too_large")
			} else {
				accept(ctx, buf[:n])
			}
		}
	})
	group.Go(func() error {
		var clients sync.WaitGroup
		defer clients.Wait()
		defer cancel()
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return err
			}
			select {
			case slots <- struct{}{}:
			default:
				_ = conn.Close()
				continue
			}
			clients.Go(func() {
				defer func() { <-slots }()
				defer func() { _ = conn.Close() }()
				stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
				defer stop()
				reader := bufio.NewReader(conn)
				for {
					if err := conn.SetReadDeadline(time.Now().Add(120 * time.Second)); err != nil {
						return
					}
					data, err := readFrame(reader, limit)
					switch {
					case err == nil:
						accept(ctx, data)
					case errors.Is(err, errOversized):
						reject(ctx, "message_too_large_or_invalid_frame")
					case errors.Is(err, errInvalidFrame):
						reject(ctx, "message_too_large_or_invalid_frame")
						return
					default:
						return
					}
				}
			})
		}
	})
	err := group.Wait()
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
