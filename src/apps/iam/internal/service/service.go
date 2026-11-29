// Package service 实现 IAM 用例、授权及事务边界。
package service

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/authorization"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service/authentication"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// Service 协调 IAM 用例、会话校验和数据存储。
type Service struct {
	Store    *repository.Store        // IAM 数据访问。
	Sessions *authentication.Sessions // 会话校验与撤销。
	Config   config.Config            // 认证策略与服务配置。
}

// Authorize 在事务中验证当前会话并判断指定权限。
// 授权只有一条路径：用户通过角色持有的权限键；没有组织或作用域分支。
func (s *Service) Authorize(ctx context.Context, action string) (decision iamclient.CapabilityDecision, err error) {
	ctx = logging.With(ctx, "operation", "iam.authorize", "action", action)
	started := time.Now()
	// 被拒主体与被拒分支必须可诊断：只有 action 的拒绝日志无法回答"谁缺什么"。
	var subject string

	defer func() {
		if err != nil || !decision.Allowed {
			reason := denialReason(err)
			level, event := slog.LevelWarn, "iam.authorization_rejected"
			switch reason {
			case "evaluation_failed":
				level, event = slog.LevelError, "iam.authorization_failed"
			case "canceled":
				level, event = slog.LevelDebug, "iam.authorization_canceled"
			}
			logging.From(ctx).Log(ctx, level, "Permission check stopped", "event", event,
				"user_id", subject, "reason", reason,
				"duration_ms", time.Since(started).Milliseconds(), "error", logging.Error(err))
		} else {
			logging.From(ctx).Debug(
				"Permission check allowed",
				"event", "iam.authorization_allowed",
				"decision_id", decision.DecisionID,
				"user_id", decision.Principal.UserID,
				"duration_ms", time.Since(started).Milliseconds(),
			)
		}
	}()
	err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		p, err := s.resolve(ctx, tx)
		if err != nil {
			return err
		}

		subject = p.UserID

		if err := s.authorizeTx(ctx, tx, p, action); err != nil {
			return err
		}

		decision = iamclient.CapabilityDecision{Allowed: true, DecisionID: uuid.NewString(), Principal: p}
		return nil
	})
	if err != nil {
		return iamclient.CapabilityDecision{}, err
	}

	return decision, nil
}

// sessionPermissions 为授权和会话投影合并同一组权限，继承的读取能力不参与角色委派。
func sessionPermissions(ctx context.Context, db repository.DB, userID uuid.UUID) ([]string, error) {
	permissions, err := repository.EffectivePermissions(ctx, db, userID)
	if err != nil {
		return nil, err
	}
	baseline, err := repository.BaselinePermissions(ctx, db)
	if err != nil {
		return nil, err
	}

	permissions = append(permissions, baseline...)
	slices.Sort(permissions)

	return slices.Compact(permissions), nil
}

// resolve 在当前事务内解析并复核逻辑会话。
func (s *Service) resolve(ctx context.Context, tx *sql.Tx) (iamclient.Principal, error) {
	id, err := uuid.Parse(s.Sessions.Manager.GetString(ctx, authentication.LogicalSessionKey))
	if err != nil {
		return iamclient.Principal{}, repository.ErrUnauthenticated
	}

	return s.Sessions.ResolveTx(ctx, tx, id, s.Sessions.Manager.Token(ctx))
}

// authorizeTx 按最新账号状态与权限键判断动作。
func (s *Service) authorizeTx(ctx context.Context, tx *sql.Tx, p iamclient.Principal, action string) error {
	permission, err := repository.ReadPermission(ctx, tx, action)
	if errors.Is(err, sql.ErrNoRows) {
		return authorization.ErrDenied
	}

	if err != nil {
		return err
	}

	userID, err := uuid.Parse(p.UserID)
	if err != nil {
		return repository.ErrUnauthenticated
	}

	permissions, err := sessionPermissions(ctx, tx, userID)
	if err != nil {
		return err
	}

	now, err := repository.DatabaseTime(ctx, tx)
	if err != nil {
		return err
	}

	return authorization.Evaluate(authorization.Snapshot{Principal: p, Permissions: permissions}, permission, now, s.Config.Auth.ReauthWindow)
}

// Manage 串行执行低频管理变更，在同一事务内重新校验操作者并写入审计。
func (s *Service) Manage(ctx context.Context, action, requestID, targetType string, targetID *uuid.UUID, change func(*sql.Tx, iamclient.Principal, map[string]any) error, additionalUsers ...uuid.UUID) (err error) {
	// 诊断只记录稳定动作和资源标识，不记录请求参数或审计扩展值。
	ctx = logging.With(ctx, "operation", action, "target_type", targetType, "target_id", targetID)
	started := time.Now()
	committed := false
	phase := "begin"
	var actorID uuid.UUID
	defer func() {
		level, outcome := slog.LevelError, "interrupted"
		if committed {
			level, outcome = slog.LevelInfo, "committed"
		}
		if err != nil {
			outcome, level = "failed", slog.LevelWarn
			if phase == "commit" {
				outcome = "commit_unconfirmed"
			}
			// 只有基础设施和数据库故障升级为 error；业务拒绝保持 warn，避免审计噪声。
			if repository.IsDatabaseError(err) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, sql.ErrConnDone) {
				level = slog.LevelError
			}
			if errors.Is(err, context.Canceled) {
				level = slog.LevelDebug
			}
		}
		logging.From(ctx).Log(
			ctx,
			level,
			"Management transaction finished",
			"event", "iam.management.completed",
			"phase", phase,
			"outcome", outcome,
			"actor_id", actorID,
			"duration_ms", time.Since(started).Milliseconds(),
			"error", logging.Error(err),
		)
	}()

	err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		phase = "lock_management"
		if err = repository.LockManagement(ctx, tx, repository.ManagementLock); err != nil {
			return err
		}

		phase = "resolve_actor"
		sessionID, err := uuid.Parse(s.Sessions.Manager.GetString(ctx, authentication.LogicalSessionKey))
		if err != nil {
			return repository.ErrUnauthenticated
		}

		if actorID, err = repository.SessionUser(ctx, tx, sessionID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return repository.ErrUnauthenticated
			}

			return err
		}

		userLocks := append([]uuid.UUID{actorID}, additionalUsers...)
		if targetType == "user" && targetID != nil {
			userLocks = append(userLocks, *targetID)
		}

		phase = "lock_users"
		if err = repository.LockUsers(ctx, tx, userLocks); err != nil {
			return err
		}

		phase = "resolve_session"
		p, err := s.resolve(ctx, tx)
		if err != nil {
			return err
		}

		phase = "authorize"
		if err = s.authorizeTx(ctx, tx, p, action); err != nil {
			return err
		}

		phase = "apply_change"
		metadata := map[string]any{}
		if err = change(tx, p, metadata); err != nil {
			return err
		}

		actorID, err = uuid.Parse(p.UserID)
		if err != nil {
			return err
		}

		phase = "append_audit"
		if err = repository.AppendAudit(ctx, tx, repository.Audit{
			ActorID:    &actorID,
			ActorName:  p.Username,
			Action:     action,
			TargetType: targetType,
			TargetID:   targetID,
			RequestID:  requestID,
			Metadata:   metadata,
		}); err != nil {
			return err
		}

		phase = "commit"
		return nil
	})
	committed = err == nil
	return err
}

// denialReason 把拒绝原因归到稳定分类，便于日志检索与告警。
func denialReason(err error) string {
	switch {
	case err == nil:
		return "unknown"
	case errors.Is(err, repository.ErrUnauthenticated):
		return "unauthenticated"
	case errors.Is(err, authorization.ErrRecentAuthRequired):
		return "recent_auth_required"
	case errors.Is(err, authorization.ErrDenied):
		return "permission_denied"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "evaluation_failed"
	}
}
