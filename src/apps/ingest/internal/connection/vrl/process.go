package vrl

import (
	"context"
	"os"
	"os/exec"
)

type child struct {
	command *exec.Cmd
	input   *os.File
	output  *os.File
}

func startChild(ctx context.Context, path string) (*child, error) {
	reader, input, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	output, writer, err := os.Pipe()
	if err != nil {
		_ = reader.Close()
		_ = input.Close()
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	defer func() { _ = writer.Close() }()

	// 子进程由 Client.Close 回收，单次编译请求结束后仍供其他请求复用。
	command := exec.CommandContext(context.WithoutCancel(ctx), path)
	command.Env = []string{}
	command.Stdin = reader
	command.Stdout = writer
	if err := command.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	return &child{command: command, input: input, output: output}, nil
}

func (process *child) roundTrip(ctx context.Context, payload []byte) ([]byte, error) {
	type exchange struct {
		data []byte
		err  error
	}
	completed := make(chan exchange, 1)
	go func() {
		if err := writeFrame(process.input, payload, maxRequest); err != nil {
			completed <- exchange{err: err}
			return
		}
		data, err := readFrame(process.output, maxReply)
		completed <- exchange{data: data, err: err}
	}()

	select {
	case result := <-completed:
		return result.data, result.err
	case <-ctx.Done():
		// 部分宿主平台的匿名管道不支持设置读写截止时间。
		// 取消时终止子进程，使管道 I/O 退出并丢弃未读完的帧。
		_ = process.command.Process.Kill()
		<-completed
		return nil, ctx.Err()
	}
}

func (process *child) close() {
	_ = process.input.Close()
	_ = process.output.Close()
	_ = process.command.Process.Kill()
	_ = process.command.Wait()
}
