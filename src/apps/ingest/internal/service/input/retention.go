package input

// RawRetention 定义接入是否留存原文以及保留天数和字节上限。
type RawRetention struct {
	Enabled  bool `json:"enabled"`
	Days     int  `json:"days"`      // 从平台接收时间起算的留存天数，范围 1 至 365。
	MaxBytes int  `json:"max_bytes"` // 单条完整原文的留存上限；超限不截断，记录 size_exceeded。
}
