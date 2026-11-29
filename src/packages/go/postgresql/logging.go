package postgresql

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/puddle/v2"

	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// queryStartedAt 是查询开始时间的上下文键，由 TraceQueryStart 写入。
type queryStartedAt struct{}

type callerReportsQueryErrors struct{}

// WithCallerReportedQueryErrors 仅供自行记录故障与恢复的轮询查询使用；慢查询仍由驱动记录。
func WithCallerReportedQueryErrors(ctx context.Context) context.Context {
	return context.WithValue(ctx, callerReportsQueryErrors{}, true)
}

// QueryTracer 只记录失败和慢查询。
// TraceQueryStartData 含 SQL 与参数，钩子只保存开始时间；
// 保留的只有 SQLSTATE、约束名和代码位置。
type QueryTracer struct{}

// TraceQueryStart 记录开始时间，随调用方上下文向内传递。
func (QueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, queryStartedAt{}, time.Now())
}

// TraceQueryEnd 只在失败或超过一秒时输出，正常快查询保持静默。
func (QueryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	started, ok := ctx.Value(queryStartedAt{}).(time.Time)
	if !ok {
		return
	}

	if errors.Is(data.Err, context.Canceled) && ctx.Err() != nil {
		// 调用方取消请求属于正常中断，保留 Debug 诊断而不触发故障告警。
		logging.From(ctx).Debug("Canceled database operation", "event", "db.canceled", "duration_ms", time.Since(started).Milliseconds())
		return
	}

	if data.Err != nil && ctx.Value(callerReportsQueryErrors{}) == true {
		return
	}
	elapsed := time.Since(started)
	if data.Err == nil && elapsed < time.Second {
		return
	}

	level := slog.LevelWarn
	event := "postgresql.slow"
	if data.Err != nil {
		level = slog.LevelError
		event = "postgresql.failed"
		var failure *pgconn.PgError
		if errors.As(data.Err, &failure) && (strings.HasPrefix(failure.Code, "23") || failure.Code == "22P02") {
			level = slog.LevelWarn
		}
	}

	log := logging.From(ctx)
	if !log.Enabled(ctx, level) {
		return
	}

	log.Log(ctx, level, "Database operation finished", "event", event, "duration_ms", elapsed.Milliseconds(), "error", logging.Error(data.Err), "source", logging.Stack())
}

// Unavailable 区分暂时无法使用 PostgreSQL 与业务约束或查询实现错误。
func Unavailable(err error) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return strings.HasPrefix(pg.Code, "08") || strings.HasPrefix(pg.Code, "53") || strings.HasPrefix(pg.Code, "57P")
	}
	var connect *pgconn.ConnectError
	var network net.Error
	return errors.As(err, &connect) || errors.As(err, &network) || errors.Is(err, puddle.ErrClosedPool) ||
		errors.Is(err, driver.ErrBadConn) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}
