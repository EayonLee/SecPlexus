package ingestion

import (
	"container/list"
	"context"
	"encoding/json"
	"sync"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
)

type ruleKey struct {
	id      uuid.UUID
	version int64
}

type cachedRule struct {
	key  ruleKey
	rule *parsingrule.Rule
}

// RuleCache 以规则 ID 和版本复用各接入协议编译的不可变规则。
type RuleCache struct {
	cold     chan struct{}
	compile  func(context.Context, json.RawMessage) (*parsingrule.Rule, error)
	mu       sync.Mutex
	programs map[ruleKey]*list.Element
	recent   list.List
}

// NewRuleCache 建立有界的进程级规则缓存。
func NewRuleCache(catalog *event.Catalog, runner *vrl.Client, limit int) *RuleCache {
	return &RuleCache{
		cold:     make(chan struct{}, 1),
		programs: make(map[ruleKey]*list.Element),
		compile: func(ctx context.Context, raw json.RawMessage) (*parsingrule.Rule, error) {
			definition, err := parsingrule.DecodeDefinition(raw)
			if err != nil {
				return nil, err
			}
			return parsingrule.Compile(ctx, runner, catalog, definition, limit)
		},
	}
}

func (service *RuleCache) program(ctx context.Context, snapshot Snapshot, raw json.RawMessage) (*parsingrule.Rule, error) {
	key := ruleKey{snapshot.RuleID, snapshot.RuleVersion}
	if rule := service.lookup(key); rule != nil {
		return rule, nil
	}
	// 常驻执行器串行编译。冷版本排队后重新查缓存，避免同一版本重复编译；已缓存版本不等待。
	select {
	case service.cold <- struct{}{}:
		defer func() { <-service.cold }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if rule := service.lookup(key); rule != nil {
		return rule, nil
	}
	program, err := service.compile(ctx, raw)
	if err != nil {
		return nil, err
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.recent.Len() == 128 {
		oldest := service.recent.Back()
		delete(service.programs, oldest.Value.(cachedRule).key)
		service.recent.Remove(oldest)
	}
	service.programs[key] = service.recent.PushFront(cachedRule{key, program})
	return program, nil
}

func (service *RuleCache) lookup(key ruleKey) *parsingrule.Rule {
	service.mu.Lock()
	defer service.mu.Unlock()
	el := service.programs[key]
	if el == nil {
		return nil
	}
	service.recent.MoveToFront(el)
	return el.Value.(cachedRule).rule
}
