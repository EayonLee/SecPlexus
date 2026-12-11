//go:build integration && ingest_vrl_runner

package ingestion

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
)

type delayedConfirmation struct {
	first              sync.Once
	publishing, resume chan struct{}
}

func (p *delayedConfirmation) Write(ctx context.Context, _, _ string, _ any) (kafka.Position, error) {
	wait := false
	p.first.Do(func() { wait = true; close(p.publishing) })
	if wait {
		select {
		case <-p.resume:
		case <-ctx.Done():
			return kafka.Position{}, ctx.Err()
		}
	}
	return kafka.Position{}, nil
}

func TestPendingConfirmationDoesNotOccupyParserWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	v, err := vrl.Open(ctx, os.Getenv("SPX_TEST_VRL_RUNNER"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	c, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	rules, err := parsingrule.BuiltinRules()
	if err != nil {
		t.Fatal(err)
	}
	r, err := parsingrule.Compile(ctx, v, c, rules[0].Definition, 65536)
	if err != nil {
		t.Fatal(err)
	}
	p := &delayedConfirmation{publishing: make(chan struct{}), resume: make(chan struct{})}
	receiver, err := NewReceiver(p, kafka.Topics{Events: "ev", Failures: "diag", SourceRecords: "raw"}, 1, 131072)
	if err != nil {
		t.Fatal(err)
	}
	s := Snapshot{InputID: uuid.New(), RuleID: uuid.New(), RuleVersion: 1}
	message := Incoming{Bytes: []byte(rules[0].Samples[0]), ReceivedAtMS: 1787000000000}
	done := make(chan error, 1)
	go func() { done <- receiver.Receive(ctx, s, message, r) }()
	select {
	case <-p.publishing:
	case err := <-done:
		t.Fatalf("before publication: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	next := receiver.Receive(ctx, s, message, r)
	close(p.resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if next != nil {
		t.Fatalf("second record during delivery: %v", next)
	}
}
