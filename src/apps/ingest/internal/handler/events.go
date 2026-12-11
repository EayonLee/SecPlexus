package handler

import (
	"errors"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// Events 按授权路由读取归档；请求字段和下载文件名不参与存储查询的构造。
type Events struct {
	Reader  service.EventReads
	Catalog *event.Catalog
}

// ReadEvent 获取标准事件、OCSF 导出或关联原文。审计守卫确定可向响应写入的时机。
func (h Events) ReadEvent(raw, download bool) func(*gin.Context) (func(), result.Code) {
	return func(c *gin.Context) (func(), result.Code) {
		id, err := uuid.Parse(c.Param("id"))
		from, e1 := time.Parse(time.RFC3339Nano, c.Query("from"))
		to, e2 := time.Parse(time.RFC3339Nano, c.Query("to"))
		format, provided := c.GetQuery("format")
		if err != nil || id == uuid.Nil || e1 != nil || e2 != nil || !from.Before(to) || to.Sub(from) > 31*24*time.Hour || (provided && format != "ocsf") {
			return nil, result.CodeInvalidRequest
		}
		document, err := h.Reader.Read(c.Request.Context(), id, from, to)
		if err != nil {
			return nil, eventReadError(c, err)
		}
		if raw {
			read, err := h.Reader.EventRaw(c.Request.Context(), document)
			if err != nil {
				return nil, eventReadError(c, err)
			}
			return rawResult(c, download, read)
		}
		if format == "ocsf" {
			document, err = h.Catalog.Export(document)
			if err != nil {
				return nil, eventReadError(c, err)
			}
			return func() {
				c.Header("Cache-Control", "no-store")
				c.Header("Content-Disposition", `attachment; filename=event.json`)
				c.Data(200, "application/json", document)
			}, result.CodeOK
		}
		return func() { result.Success(c.Writer, document) }, result.CodeOK
	}
}

// ReadInputRaw 用接入 ID、记录 ID 和接收时间定位原始字节。
func (h Events) ReadInputRaw(download bool) func(*gin.Context) (func(), result.Code) {
	return func(c *gin.Context) (func(), result.Code) {
		input, e1 := uuid.Parse(c.Param("id"))
		record, e2 := uuid.Parse(c.Param("record"))
		ms, e3 := strconv.ParseInt(c.Query("received_at"), 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || input == uuid.Nil || record == uuid.Nil || !event.StorableMillis(ms) {
			return nil, result.CodeInvalidRequest
		}
		read, err := h.Reader.InputRaw(c.Request.Context(), input, record, ms)
		if err != nil {
			return nil, eventReadError(c, err)
		}
		return rawResult(c, download, read)
	}
}

func eventReadError(c *gin.Context, err error) result.Code {
	if errors.Is(err, service.ErrEventMissing) {
		return result.CodeNotFound
	}
	logging.From(c.Request.Context()).Error("Could not read event data", "event", "ingest.storage.read_failed", "error", logging.Error(err))
	return result.CodeServiceUnavailable
}

func rawResult(c *gin.Context, download bool, read service.RawRead) (func(), result.Code) {
	if download {
		if read.Status != "available" {
			return nil, result.CodeNotFound
		}
		return func() {
			c.Header("Cache-Control", "no-store")
			c.Header("Content-Disposition", "attachment; filename=raw-data.bin")
			c.Data(200, "application/octet-stream", read.Bytes)
		}, result.CodeOK
	}
	var size *int
	var value *string
	if read.Status == "available" {
		n := len(read.Bytes)
		size = &n
		if utf8.Valid(read.Bytes) {
			s := string(read.Bytes)
			value = &s
		} else {
			read.Status = "binary"
		}
	}
	return func() {
		result.Success(c.Writer, gin.H{"status": read.Status, "raw_data": value, "size_bytes": size, "expires_at": read.ExpiresAt})
	}, result.CodeOK
}
