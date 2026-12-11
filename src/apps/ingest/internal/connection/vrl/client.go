// Package vrl 管理 Ingest 的官方 VRL 执行器子进程。
package vrl

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const exchangeTimeout = 10 * time.Second

// ErrUnavailable 表示执行器或进程通信暂时故障。
var ErrUnavailable = errors.New("VRL runner unavailable")

// Diagnostic 保存编译诊断码和从 1 开始的行及 UTF-16 列号。
type Diagnostic struct {
	Code    int    `json:"code"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Message string `json:"message"`
}

// CompileError 返回脚本校验失败和编辑器定位信息。
type CompileError struct {
	Code        string
	Diagnostics []Diagnostic
}

func (e *CompileError) Error() string { return "VRL compile: " + e.Code }

// Record 携带原报文字节及 UTC Unix 毫秒接收时间。
type Record struct {
	Message      []byte `json:"message"`
	ReceivedAtMS int64  `json:"received_at_ms"`
}

// Candidate 保留 JSON 对象或无效候选在原始输出中的位置。
// 字段映射从 Fields 解码并保留 JSON 数字精度。
type Candidate struct {
	Type   string          `json:"type"`
	Fields json.RawMessage `json:"fields"`
}

// RecordResult 包含一条报文的有序候选或稳定解析错误码。
type RecordResult struct {
	Candidates []Candidate `json:"candidates"`
	Code       string      `json:"error"`
}

type request struct {
	Operation    string   `json:"op"`
	Source       *string  `json:"source,omitempty"`
	MessageLimit int      `json:"message_limit,omitempty"`
	Program      string   `json:"program,omitempty"`
	Records      []Record `json:"records,omitempty"`
}

type response struct {
	Protocol    int            `json:"protocol"`
	Engine      string         `json:"engine"`
	Program     string         `json:"program"`
	Code        string         `json:"error"`
	Diagnostics []Diagnostic   `json:"diagnostics"`
	Records     []RecordResult `json:"records"`
}

// Client 管理单个常驻执行器，并在私有管道上串行交换帧。
type Client struct {
	path   string
	lane   chan struct{}
	child  *child
	closed bool
}

// Program 保留脚本源码和限制，以便缓存淘汰或子进程重启后重编译。
type Program struct {
	client       *Client
	id           string
	source       string
	messageLimit int
}

// Open 启动本地执行器并校验协议及引擎版本。
func Open(ctx context.Context, path string) (*Client, error) {
	client := &Client{path: path, lane: make(chan struct{}, 1)}
	if err := client.start(ctx); err != nil {
		return nil, err
	}
	return client, nil
}

// Close 回收执行器子进程及其私有管道。
func (client *Client) Close() {
	client.lane <- struct{}{}
	defer func() { <-client.lane }()
	client.closed = true
	client.stop()
}

// Compile 使用与实时接入相同的运行时编译脚本。
func (client *Client) Compile(ctx context.Context, source string, messageLimit int) (*Program, error) {
	if len(source) > 64*1024 {
		return nil, &CompileError{Code: "script_too_large"}
	}
	if messageLimit <= 0 || messageLimit > maxInput {
		return nil, errors.New("invalid VRL message limit")
	}
	if err := client.enter(ctx); err != nil {
		return nil, err
	}
	defer func() { <-client.lane }()
	id, err := client.compile(ctx, source, messageLimit)
	if err != nil {
		return nil, err
	}
	return &Program{client: client, id: id, source: source, messageLimit: messageLimit}, nil
}

func (client *Client) compile(ctx context.Context, source string, messageLimit int) (string, error) {
	reply, err := client.exchange(ctx, request{Operation: "compile", Source: &source, MessageLimit: messageLimit})
	if err != nil {
		return "", err
	}
	switch reply.Code {
	case "script_too_large", "invalid_script":
		return "", &CompileError{Code: reply.Code, Diagnostics: reply.Diagnostics}
	case "":
		if reply.Program != "" {
			return reply.Program, nil
		}
	}
	return "", client.invalidate("invalid compile response")
}

// Execute 在批次预算内解析日志，保留报文及候选顺序。
func (program *Program) Execute(ctx context.Context, records []Record) ([]RecordResult, error) {
	if len(records) == 0 || len(records) > maxBatch {
		return nil, errors.New("invalid VRL batch size")
	}
	results := make([]RecordResult, len(records))
	accepted := make([]Record, 0, len(records))
	indices := make([]int, 0, len(records))
	var encoded int
	for index, record := range records {
		if len(record.Message) > program.messageLimit {
			results[index].Code = "message_too_large"
			continue
		}
		if record.Message == nil {
			record.Message = []byte{}
		}
		encoded += base64.StdEncoding.EncodedLen(len(record.Message))
		accepted = append(accepted, record)
		indices = append(indices, index)
	}
	if len(accepted) == 0 {
		return results, nil
	}
	if encoded > maxRequest-4096 {
		return nil, errFrameSize
	}

	client := program.client
	if err := client.enter(ctx); err != nil {
		return nil, err
	}
	defer func() { <-client.lane }()
	call := request{Operation: "execute", Program: program.id, Records: accepted}
	reply, err := client.exchange(ctx, call)
	if err != nil {
		return nil, err
	}
	if reply.Code == "program_evicted" {
		id, err := client.compile(ctx, program.source, program.messageLimit)
		if err != nil {
			return nil, err
		}
		call.Program = id
		reply, err = client.exchange(ctx, call)
		if err != nil {
			return nil, err
		}
	}
	if reply.Code != "" || len(reply.Records) != len(accepted) {
		return nil, client.invalidate("invalid execute response")
	}
	for index, destination := range indices {
		results[destination] = reply.Records[index]
	}
	return results, nil
}

func (client *Client) enter(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case client.lane <- struct{}{}:
	}
	if err := ctx.Err(); err != nil {
		<-client.lane
		return err
	}
	if client.closed {
		<-client.lane
		return ErrUnavailable
	}
	if client.child == nil {
		if err := client.start(ctx); err != nil {
			<-client.lane
			return err
		}
	}
	return nil
}

func (client *Client) start(ctx context.Context) error {
	process, err := startChild(ctx, client.path)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	client.child = process
	reply, err := client.exchange(ctx, request{Operation: "hello"})
	if err != nil {
		return err
	}
	if reply.Code != "" || reply.Protocol != protocolVersion || reply.Engine != engineVersion {
		return client.invalidate("runner version mismatch")
	}
	return nil
}

func (client *Client) exchange(ctx context.Context, call request) (response, error) {
	var reply response
	if err := ctx.Err(); err != nil {
		return reply, err
	}
	payload, err := json.Marshal(call)
	if err != nil {
		return reply, err
	}
	ctx, cancel := context.WithTimeout(ctx, exchangeTimeout)
	defer cancel()
	data, err := client.child.roundTrip(ctx, payload)
	if err == nil {
		err = json.Unmarshal(data, &reply)
	}
	if err != nil {
		client.stop()
		if ctx.Err() != nil {
			return reply, errors.Join(ErrUnavailable, ctx.Err())
		}
		return reply, fmt.Errorf("%w: invalid or interrupted exchange", ErrUnavailable)
	}
	return reply, nil
}

func (client *Client) invalidate(reason string) error {
	client.stop()
	return fmt.Errorf("%w: %s", ErrUnavailable, reason)
}

func (client *Client) stop() {
	if client.child != nil {
		client.child.close()
		client.child = nil
	}
}
