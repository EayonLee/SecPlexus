package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/ingestion"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

type deviceQuota interface {
	Allow(context.Context, uuid.UUID, float64, int) (bool, error)
}

// DeviceEvents 实现独立于用户会话的 HTTP 设备推送契约。
type DeviceEvents struct {
	receiver  *ingestion.HTTPReceiver
	quota     deviceQuota
	slots     chan struct{}
	bodyBytes int
	rate      float64
	burst     int
}

// NewDeviceEvents 设置请求体上限、并发额度和每个接入的限流参数。
func NewDeviceEvents(receiver *ingestion.HTTPReceiver, quota deviceQuota, concurrency, bodyBytes int, rate float64, burst int) *DeviceEvents {
	return &DeviceEvents{receiver: receiver, quota: quota, slots: make(chan struct{}, concurrency), bodyBytes: bodyBytes, rate: rate, burst: burst}
}

// Receive 校验设备令牌、消耗配额并确认已经处理的报文前缀。
func (handler *DeviceEvents) Receive(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	content, _, _ := strings.Cut(c.ContentType(), ";")
	lines := false
	switch strings.TrimSpace(content) {
	case "", "application/json":
	case "application/x-ndjson", "application/ndjson", "text/plain":
		lines = true
	default:
		result.Fail(c.Writer, result.CodeUnsupportedMediaType)
		return
	}

	scheme, token, _ := strings.Cut(c.GetHeader("Authorization"), " ")
	token = strings.TrimSpace(token)
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		result.Fail(c.Writer, result.CodeUnauthenticated)
		return
	}
	select {
	case handler.slots <- struct{}{}:
		defer func() { <-handler.slots }()
	default:
		result.Fail(c.Writer, result.CodeServiceUnavailable)
		return
	}

	ctx := c.Request.Context()
	target, err := handler.receiver.Authorize(ctx, id, token)
	switch {
	case errors.Is(err, ingestion.ErrInputMissing):
		result.Fail(c.Writer, result.CodeNotFound)
		return
	case errors.Is(err, ingestion.ErrInvalidToken):
		result.Fail(c.Writer, result.CodeUnauthenticated)
		return
	case err != nil:
		result.Fail(c.Writer, result.CodeServiceUnavailable)
		return
	}
	allowed, err := handler.quota.Allow(ctx, id, handler.rate, handler.burst)
	if err != nil {
		result.Fail(c.Writer, result.CodeServiceUnavailable)
		return
	}
	if !allowed {
		result.Fail(c.Writer, result.CodeRateLimited)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, int64(handler.bodyBytes)))
	if err != nil {
		result.Fail(c.Writer, result.CodePayloadTooLarge)
		return
	}
	records, tooMany := frameRequest(body, lines)
	if tooMany {
		result.Fail(c.Writer, result.CodePayloadTooLarge)
		return
	}
	if len(records) == 0 {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}

	accepted := 0
	for _, record := range records {
		if err := handler.receiver.Accept(ctx, target, record); err != nil {
			break
		}
		accepted++
	}
	status := http.StatusAccepted
	if accepted == 0 {
		status = http.StatusServiceUnavailable
		c.Header("Retry-After", "1")
	}
	c.JSON(status, gin.H{"accepted": accepted, "rejected": len(records) - accepted})
}

func frameRequest(body []byte, lines bool) ([][]byte, bool) {
	const whitespace = " \t\r\n\f"
	if !lines {
		if len(bytes.Trim(body, whitespace)) == 0 {
			return nil, false
		}
		return [][]byte{body}, false
	}
	records := make([][]byte, 0, 16)
	for line := range bytes.SplitSeq(body, []byte{'\n'}) {
		line = bytes.TrimSuffix(line, []byte{'\r'})
		if len(bytes.Trim(line, whitespace)) == 0 {
			continue
		}
		if len(records) == 1000 {
			return nil, true
		}
		records = append(records, line)
	}
	return records, false
}
