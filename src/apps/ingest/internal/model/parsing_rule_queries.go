package model

// ParsingRuleListQuery 绑定规则列表筛选，IDs 用于批量取得绑定规则名称。
type ParsingRuleListQuery struct {
	ListQuery
	ClassUID  *int32   `form:"class_uid" binding:"omitempty,gte=0"`
	Origin    string   `form:"origin" binding:"omitempty,oneof=builtin custom"`
	ParseType string   `form:"parse_type" binding:"omitempty,oneof=json cef kv regex delimiter"`
	IDs       []string `form:"id" binding:"max=100,dive,uuid"`
}
