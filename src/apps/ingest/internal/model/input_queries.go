package model

// InputListQuery 绑定接入点列表筛选。
type InputListQuery struct {
	ListQuery
	Protocol      string  `form:"protocol" binding:"omitempty,oneof=http syslog kafka"`
	Status        string  `form:"status" binding:"omitempty,oneof=enabled disabled"`
	ParsingRuleID *string `form:"parsing_rule_id" binding:"omitempty,uuid"`
	ExactName     string  `form:"name" binding:"max=100"`
	SyslogPort    *int32  `form:"syslog_port" binding:"omitempty,min=1024,max=65535"`
}

// ParsingRuleInputCountsQuery 限定统计数据接入数量的解析规则 ID。
type ParsingRuleInputCountsQuery struct {
	IDs []string `form:"id" binding:"min=1,max=100,dive,uuid"`
}
