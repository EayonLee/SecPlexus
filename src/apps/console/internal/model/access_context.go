// Package model 定义 Console 的公开协议。
package model

// AccessContext 返回已授权的身份上下文。
type AccessContext struct {
	DecisionID string `json:"decision_id"`
	UserID     string `json:"user_id"`
}
