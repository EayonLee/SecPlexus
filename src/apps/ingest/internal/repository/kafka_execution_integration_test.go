//go:build integration

package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
)

func TestKafkaPreparationFreezesRuleAndFirstReceiveTime(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	store, err := Open(ctx, testutil.PostgreSQL(t, ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	rule, input, topic := uuid.New(), uuid.New(), uuid.New()
	_, err = store.db.ExecContext(ctx, `INSERT INTO ingest.parsing_rules (id,name,vendor_name,product_name,rule_definition,samples) VALUES ($1,'rule','vendor','product','{"parser":{"type":"vrl","source":"."},"output_mappings":[{}],"event_contract_version":"v1"}',ARRAY['{}'])`, rule)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.ExecContext(ctx, `INSERT INTO ingest.inputs (id,name,protocol,parsing_rule_id,configuration,enabled) VALUES ($1,'source','kafka',$2,'{"start_position":"earliest","raw_retention":{"enabled":false}}',true)`, input, rule)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := store.SocketInputs(ctx, "kafka")
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	first, err := store.PrepareKafka(ctx, rows[0], topic, 1, 90, now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.ExecContext(ctx, `UPDATE ingest.parsing_rules SET name='updated',version=version+1 WHERE id=$1`, rule)
	if err != nil {
		t.Fatal(err)
	}
	rows, err = store.SocketInputs(ctx, "kafka")
	if err != nil {
		t.Fatal(err)
	}
	retry, err := store.PrepareKafka(ctx, rows[0], topic, 1, 90, now.Add(time.Hour))
	if err != nil || retry.ParsingRuleName != first.ParsingRuleName || retry.ReceivedAt != first.ReceivedAt {
		t.Fatal(retry, err)
	}
	next, err := store.PrepareKafka(ctx, rows[0], topic, 1, 91, now.Add(time.Hour))
	if err != nil || next.ParsingRuleName != "updated" {
		t.Fatal(next, err)
	}
	_, err = store.PrepareKafka(ctx, rows[0], topic, 1, 90, now)
	if !errors.Is(err, ErrEarlierOffset) {
		t.Fatal(err)
	}
	_, err = store.PrepareKafka(ctx, rows[0], uuid.New(), 1, 92, now)
	if !errors.Is(err, ErrKafkaIdentity) {
		t.Fatal(err)
	}
}
