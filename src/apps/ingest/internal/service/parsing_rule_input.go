package service

import "encoding/json"

// SaveParsingRuleInput 是保存解析规则及提交验证样本的用例参数。
type SaveParsingRuleInput struct {
	ID              string
	Name            string
	Vendor          string
	Product         string
	Definition      json.RawMessage
	Samples         []string
	ExpectedVersion int32
	AuthorID        *string
}
