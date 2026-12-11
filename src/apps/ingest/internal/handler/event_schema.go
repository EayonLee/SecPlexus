package handler

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// EventSchema 向解析规则工作台提供版本化 OCSF 字段目录。
func EventSchema() gin.HandlerFunc {
	// 查询界面首次访问时才构建展示视图。接入工作协程只依赖事件校验目录。
	load := sync.OnceValues(event.LoadDirectory)
	return func(c *gin.Context) {
		directory, err := load()
		if err != nil {
			result.Fail(c.Writer, result.CodeServiceUnavailable)
			return
		}
		if version := c.Query("contract_version"); version != "" && version != directory.Version {
			result.Fail(c.Writer, result.CodeNotFound)
			return
		}
		var data json.RawMessage
		if id, ok := c.Params.Get("class"); ok {
			uid, err := strconv.ParseInt(id, 10, 64)
			if err != nil || uid < 0 {
				result.Fail(c.Writer, result.CodeInvalidRequest)
				return
			}
			data = directory.Classes[uid]
		} else if strings.HasSuffix(c.FullPath(), "/fields") {
			data = directory.Fields
		} else {
			data = directory.Summary
		}
		if data == nil {
			result.Fail(c.Writer, result.CodeNotFound)
			return
		}
		result.Success(c.Writer, data)
	}
}
