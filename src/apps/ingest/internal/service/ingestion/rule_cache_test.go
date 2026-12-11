package ingestion

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
)

func TestConcurrentColdRuleVersionsCompileOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := NewRuleCache(nil, nil, 1024)
		var loads atomic.Int64
		resume := make(chan struct{})
		cache.compile = func(ctx context.Context, _ json.RawMessage) (*parsingrule.Rule, error) {
			loads.Add(1)
			select {
			case <-resume:
				return new(parsingrule.Rule), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		snapshot := Snapshot{RuleID: uuid.New(), RuleVersion: 1}
		var calls sync.WaitGroup
		var rules [8]*parsingrule.Rule
		for idx := range rules {
			calls.Go(func() {
				rule, err := cache.program(t.Context(), snapshot, nil)
				if err != nil {
					t.Error(err)
				}
				rules[idx] = rule
			})
		}
		synctest.Wait()
		count := loads.Load()
		close(resume)
		calls.Wait()
		if count != 1 {
			t.Fatalf("cold version required %d compilations", count)
		}
		for _, rule := range rules {
			if rule != rules[0] {
				t.Fatal("different programs for the same immutable rule version")
			}
		}
		snapshot.RuleVersion++
		if next, err := cache.program(t.Context(), snapshot, nil); err != nil || next == rules[0] {
			t.Fatal("new version did not compile its own program", err)
		}
	})
}

func TestFailedRuleCompilationCanRetry(t *testing.T) {
	cache := NewRuleCache(nil, nil, 1024)
	snapshot := Snapshot{RuleID: uuid.New(), RuleVersion: 1}
	fail := errors.New("runner temporarily unavailable")
	cache.compile = func(context.Context, json.RawMessage) (*parsingrule.Rule, error) { return nil, fail }
	if _, err := cache.program(t.Context(), snapshot, nil); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	cache.compile = func(context.Context, json.RawMessage) (*parsingrule.Rule, error) { return new(parsingrule.Rule), nil }
	if _, err := cache.program(t.Context(), snapshot, nil); err != nil {
		t.Fatal(err)
	}
}
