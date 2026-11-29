// Package httpchannel 实现设备主动推送通道。
//
// 契约（spec）：POST /api/v1/ingest/events/{input_id}，Bearer 令牌按接入点校验，
// 请求体 10 MiB、数组 1000 条上限，成功 202 返回受理计数；
// 响应只确认已发布到标准或诊断主题的连续前缀。
package httpchannel

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule/parser"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/pipeline"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

const (
	// DefaultMaxBodyBytes 是请求体上限的默认值，与 spec 一致；超出返回 413。
	DefaultMaxBodyBytes int64 = 10 << 20
	// MaxBatch 是一次请求允许的事件条数上限；超出返回 413。
	MaxBatch        = 1000
	deliveryTimeout = 15 * time.Second
)

// acceptedContentTypes 是允许的请求体类型。
var acceptedContentTypes = map[string]struct{}{
	"application/json": {},
	"text/plain":       {},
}

// Channel 是 HTTP 通道。
type Channel struct {
	registry input.Lookup       // 接入点与令牌查询。
	limiter  Limiter            // 每接入点频率限制。
	pipeline *pipeline.Pipeline // 受理后的解析与发布。

	// MaxBodyBytes 是请求体上限；零值使用 DefaultMaxBodyBytes。
	// 由配置注入而不是读全局：同一进程里不同部署可以给不同上限。
	MaxBodyBytes int64
	// MaxConcurrentRequests 由服务配置注入。独立构造处理器时，零表示不限制并发。
	MaxConcurrentRequests int
	activeRequests        atomic.Int64
	rateRejections        rejectionWindow
	capacityRejections    rejectionWindow
	limiterFailures       rejectionWindow
}

// 每种拒绝原因独立计数，一分钟内立即记录首例，窗口结束时汇总重复次数。
type rejectionWindow struct{ count atomic.Int64 }

func (w *rejectionWindow) record(ctx context.Context, level slog.Level, message, inputID, reason string, attrs ...any) {
	if w.count.Add(1) != 1 {
		return
	}
	time.AfterFunc(time.Minute, func() {
		if count := w.count.Swap(0); count > 1 {
			logging.From(context.Background()).Log(context.Background(), level, "Push rejections counted", "event", "ingest.receive_rejection_summary", "reason", reason, "count", count)
		}
	})
	fields := append([]any{"event", "ingest.receive_rejected", "input_id", inputID, "reason", reason}, attrs...)
	logging.From(ctx).Log(ctx, level, message, fields...)
}

// New 创建 HTTP 通道。
func New(registry input.Lookup, limiter Limiter, line *pipeline.Pipeline) *Channel {
	return &Channel{registry: registry, limiter: limiter, pipeline: line}
}

// ServeHTTP 让通道能独立挂到标准 mux（测试、直连反向代理）。',
// 路由层自己解析路径参数时请直接调用 Handle。',
func (c *Channel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.Handle(w, r, r.PathValue("input_id"))
}

// Handle 处理一次设备推送。sourceID 由路由层解析后传入——
// 通道不假设自己被哪种路由器挂载（gin 的 :param 与标准库的 {param} 语法不同）。
// 每个失败分支都必须有明确状态码：设备侧靠状态码决定重试策略。
func (c *Channel) Handle(w http.ResponseWriter, r *http.Request, sourceID string) {
	if sourceID == "" {
		writeError(w, http.StatusNotFound, "unknown source")
		return
	}

	entry, ok := c.authorize(w, r, sourceID)
	if !ok {
		return
	}

	if !contentTypeAllowed(r.Header.Get("Content-Type")) {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported content type")
		return
	}

	if err := c.limiter.Allow(r.Context(), entry.ID); err != nil {
		if r.Context().Err() != nil && errors.Is(err, r.Context().Err()) {
			writeError(w, http.StatusServiceUnavailable, "request canceled")
			return
		}
		if errors.Is(err, ErrRateLimited) {
			c.rateRejections.record(r.Context(), slog.LevelWarn, "Push rate limit reached", entry.ID, "rate_limited")
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusTooManyRequests, "rate limited")

			return
		}

		c.limiterFailures.record(r.Context(), slog.LevelError, "Push rate limiter unavailable", entry.ID, "rate_limiter_unavailable", "error", logging.Error(err))
		// 限流后端不可用时拒绝：放行等于关掉防护。
		writeError(w, http.StatusServiceUnavailable, "rate limiter unavailable")

		return
	}

	activeRequests := c.activeRequests.Add(1)
	defer c.activeRequests.Add(-1)
	if c.MaxConcurrentRequests > 0 && activeRequests > int64(c.MaxConcurrentRequests) {
		c.capacityRejections.record(r.Context(), slog.LevelWarn, "Push capacity reached", entry.ID, "capacity", "limit", c.MaxConcurrentRequests)
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, "ingest request capacity reached")
		return
	}

	body, ok := c.readBody(w, r)
	if !ok {
		return
	}

	// 拆分顺序：映射声明了多行合并就先用它把连续行合成逻辑消息，
	// 否则按线格式拆分。多行合并必须在解析之前，否则堆栈会被切成独立事件。
	messages, err := splitBody(entry, r.Header.Get("Content-Type"), body)
	if errors.Is(err, parser.ErrBatchLimit) {
		writeError(w, http.StatusRequestEntityTooLarge, "batch exceeds limit")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "malformed payload")
		return
	}

	received := time.Now()
	delivery, cancel := context.WithTimeout(r.Context(), deliveryTimeout)
	defer cancel()

	receipts := make([]<-chan struct{}, 0, len(messages))
	var queueErr error
	for _, message := range messages {
		confirmed, submitErr := c.pipeline.SubmitTracked(delivery, entry, message, received)
		if submitErr != nil {
			queueErr = submitErr
			break
		}
		receipts = append(receipts, confirmed)
	}

	accepted := 0
waiting:
	for _, confirmed := range receipts {
		// 到达期限时仍计入已经确认的记录。
		select {
		case <-confirmed:
		default:
			select {
			case <-confirmed:
			case <-delivery.Done():
				break waiting
			case <-c.pipeline.Done():
				break waiting
			}
		}
		accepted++
	}

	// 一条都没受理：这是"现在收不了"，不是"收下了"。返回 503 让设备重推，
	// 而不是用 202 假装成功——后者会让设备不重试，数据真丢。
	if accepted < len(messages) {
		phase, event, cause := "confirm", "ingest.delivery_unconfirmed", delivery.Err()
		if queueErr != nil {
			phase, event, cause = "enqueue", "ingest.submit_aborted", queueErr
		} else if cause == nil {
			phase = "pipeline_stopped"
		}
		status := http.StatusAccepted
		if accepted == 0 {
			status = http.StatusServiceUnavailable
		}
		confirmedCount := accepted
		// 响应仅确认连续前缀；后面的独立 Kafka 确认也可用于排障。
		for _, receipt := range receipts[accepted:] {
			select {
			case <-receipt:
				confirmedCount++
			default:
			}
		}
		logging.From(r.Context()).Warn("Push delivery incomplete",
			"event", event, "input_id", entry.ID, "phase", phase, "status", status,
			"total", len(messages), "queued", len(receipts), "not_queued", len(messages)-len(receipts),
			"confirmed_prefix", accepted, "confirmed", confirmedCount, "unconfirmed", len(receipts)-confirmedCount,
			"error", logging.Error(cause))
	}
	if accepted == 0 {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, "pipeline unavailable")
		return
	}

	// 部分受理：如实报数并给出重试提示。已受理的部分不可撤销，
	// 但设备据此知道还有没送进去的。
	if accepted < len(messages) {
		w.Header().Set("Retry-After", "1")
	}

	writeAccepted(w, accepted, len(messages)-accepted)
}

// splitBody 按映射与请求体类型把报文切成消息。
func splitBody(entry input.Entry, contentType string, body []byte) ([][]byte, error) {

	return parser.SplitLimited(splitMode(entry, contentType), body, MaxBatch)
}

// splitMode 决定用什么线格式拆分请求体。
// 挂了规则就用规则声明的模式；未挂规则时按请求体类型推断：
// text/plain 一行一条，其余按 JSON（数组与 NDJSON 都能拆）。
func splitMode(entry input.Entry, contentType string) string {
	if entry.ParsingRule != nil {
		return entry.ParsingRule.Definition().Parse.Mode
	}

	mediaType, _, err := mime.ParseMediaType(contentType)
	if err == nil && mediaType == "text/plain" {
		// 行模式：Split 对非 JSON 模式按行拆分。
		return parser.ModeLines
	}

	return parser.ModeJSON
}

// authorize 校验 Bearer 令牌与路径上的接入点是否配对。
// 令牌属于 A 而路径写 B 必须拒绝：否则一个令牌能往任意接入点写事件。
func (c *Channel) authorize(w http.ResponseWriter, r *http.Request, sourceID string) (input.Entry, bool) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" {
		writeError(w, http.StatusUnauthorized, "missing token")
		return input.Entry{}, false
	}

	entry, ok := c.registry.ByTokenDigest(input.DigestToken(token))
	if !ok || !sameID(entry.ID, sourceID) {
		writeError(w, http.StatusUnauthorized, "invalid token")
		return input.Entry{}, false
	}

	return entry, true
}

// bearerToken 取出 Authorization 头里的令牌。
func bearerToken(header string) string {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return ""
	}

	return strings.TrimSpace(header[len(prefix):])
}

// sameID 做常数时间比较：令牌与标识都是秘密，比较时间不应泄露前缀匹配长度。
func sameID(left, right string) bool {
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

// contentTypeAllowed 判断请求体类型；缺省按 JSON 处理（部分设备不发该头）。
func contentTypeAllowed(header string) bool {
	if header == "" {
		return true
	}

	mediaType, _, err := mime.ParseMediaType(header)
	if err != nil {
		return false
	}

	_, ok := acceptedContentTypes[mediaType]
	return ok
}

// readBody 读取请求体并强制大小上限。
func (c *Channel) readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	limit := c.MaxBodyBytes
	if limit <= 0 {
		limit = DefaultMaxBodyBytes
	}

	reader := http.MaxBytesReader(w, r.Body, limit)

	body, err := io.ReadAll(reader)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload exceeds limit")

			return nil, false
		}

		writeError(w, http.StatusBadRequest, "cannot read payload")
		return nil, false
	}

	return body, true
}

// response 是设备侧看到的响应体。
// rejected 显式给出：设备据此判断是否需要重推剩余部分。
type response struct {
	Accepted int `json:"accepted"`
	Rejected int `json:"rejected,omitempty"`
}

// writeAccepted 返回 202 与真实受理计数。
func writeAccepted(w http.ResponseWriter, accepted, rejected int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(response{Accepted: accepted, Rejected: rejected})
}

// writeError 返回统一的错误体；不泄露内部细节。
func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
