package eventstore

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	ddl "github.com/EayonLee/SecPlexus/src/apps/ingest/migrations/clickhouse"
)

type column struct{ Name, Type, Comment string }

// RenderDDL 根据冻结的物理列快照生成与命令行同步的建表语句。
func RenderDDL() (string, error) {
	var cols []column
	if err := json.Unmarshal([]byte(ddl.Columns), &cols); err != nil {
		return "", err
	}
	lines := make([]string, len(cols))
	for i, c := range cols {
		lines[i] = fmt.Sprintf("    %s %s COMMENT '%s'", c.Name, c.Type, strings.ReplaceAll(c.Comment, "'", "''"))
	}
	return strings.Replace(ddl.EventTable, "{{.}}", strings.Join(lines, ",\n"), 1), nil
}

// Migrate 可在未创建数据库或部分 DDL 已成功时重试。结构验收通过才写入账本。
func (s *Store) Migrate(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	checksum := fmt.Sprintf("%x", sha256.Sum256([]byte(ddl.EventTable+"\x00"+ddl.Columns+"\x00"+ddl.SourceTable)))
	for _, query := range []string{"CREATE DATABASE IF NOT EXISTS " + s.db, strings.Replace(ddl.Ledger, "spx.", s.db+".", 1)} {
		if err := s.conn.Exec(ctx, query); err != nil {
			return err
		}
	}
	var sums []string
	if err := s.conn.QueryRow(ctx, "SELECT groupUniqArray(checksum) FROM "+s.db+".event_schema_migrations WHERE version=1").Scan(&sums); err != nil {
		return err
	}
	if len(sums) > 0 {
		if len(sums) != 1 || sums[0] != checksum {
			return errors.New("event migration checksum differs")
		}
		return s.CheckSchema(ctx)
	}
	events, err := RenderDDL()
	if err != nil {
		return err
	}
	for _, query := range []string{strings.Replace(events, "CREATE TABLE spx.", "CREATE TABLE IF NOT EXISTS "+s.db+".", 1), strings.Replace(ddl.SourceTable, "EXISTS source_records", "EXISTS "+s.db+".source_records", 1)} {
		if err = s.conn.Exec(ctx, query); err != nil {
			return err
		}
	}
	if err = s.CheckSchema(ctx); err != nil {
		return err
	}
	return s.conn.Exec(ctx, "INSERT INTO "+s.db+".event_schema_migrations (version,checksum) VALUES (1,?)", checksum)
}

// CheckSchema 核对事件与原文两张表的列、排序、分区和留存约束。
func (s *Store) CheckSchema(ctx context.Context) error {
	if err := s.checkTable(ctx, false); err != nil {
		return err
	}
	return s.checkTable(ctx, true)
}

func (s *Store) checkTable(ctx context.Context, source bool) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	var cols []column
	table, order, partition := "events", "class_uid,event_time,event_id", "toYYYYMM(event_time)"
	if source {
		table, order, partition = "source_records", "input_id,received_at,source_record_id", "toYYYYMM(received_at)"
		cols = []column{{"input_id", "UUID", ""}, {"received_at", "DateTime64(3, 'UTC')", ""}, {"source_record_id", "UUID", ""}, {"expires_at", "DateTime64(3, 'UTC')", ""}, {"raw_data", "String", ""}, {"size_bytes", "UInt32", ""}}
	} else {
		if err := json.Unmarshal([]byte(ddl.Columns), &cols); err != nil {
			return err
		}
		cols = append(cols, column{"parse_outcome", "LowCardinality(String)", "解析结果：ok、partial 或 error"})
	}
	rows, err := s.conn.Query(ctx, "SELECT name,type,comment,default_kind,default_expression FROM system.columns WHERE database=? AND table=? ORDER BY position", s.db, table)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	i := 0
	for rows.Next() {
		var col column
		var def, expr string
		if err = rows.Scan(&col.Name, &col.Type, &col.Comment, &def, &expr); err != nil {
			return err
		}
		if i >= len(cols) || col.Name != cols[i].Name || col.Type != cols[i].Type || !source && col.Comment != cols[i].Comment {
			return fmt.Errorf("unexpected column %s.%s", table, col.Name)
		}
		expectedDef, expectedExpr := "", ""
		if col.Name == "parse_outcome" {
			expectedDef, expectedExpr = "DEFAULT", "'ok'"
		}
		if def != expectedDef || expr != expectedExpr {
			return fmt.Errorf("unexpected default for %s.%s", table, col.Name)
		}
		i++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if i != len(cols) {
		return fmt.Errorf("unexpected %s column count", table)
	}
	var engine, part, sorting, primary, sql string
	if err = s.conn.QueryRow(ctx, "SELECT engine,partition_key,sorting_key,primary_key,create_table_query FROM system.tables WHERE database=? AND name=?", s.db, table).Scan(&engine, &part, &sorting, &primary, &sql); err != nil {
		return err
	}
	compact := func(v string) string { return strings.ReplaceAll(strings.Join(strings.Fields(v), ""), "`", "") }
	if engine != "ReplacingMergeTree" || compact(part) != partition || compact(sorting) != order || compact(primary) != order {
		return fmt.Errorf("unexpected storage key for %s", table)
	}
	compactDDL := compact(sql)
	_, ttl, _ := strings.Cut(compactDDL, "TTL")
	if source {
		ttl, _, _ = strings.Cut(ttl, "SETTINGS")
		if ttl != "toDateTime(expires_at)" && ttl != "toDateTime(expires_at)DELETE" {
			return errors.New("source retention differs")
		}
	} else if ttl != "" || strings.Count(compactDDL, "CONSTRAINT") != 1 || !strings.Contains(compactDDL, "CONSTRAINTevent_parse_outcomeCHECKparse_outcomeIN('ok','partial','error')") {
		return errors.New("event retention or constraint differs")
	}
	return nil
}

// CheckReadPermissions 以 API 账号验证两张表的最小点查授权。
func (s *Store) CheckReadPermissions(ctx context.Context) error {
	for _, table := range []string{"events", "source_records"} {
		if err := s.checkGrant(ctx, "SELECT", table); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) checkGrant(ctx context.Context, grant, table string) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	var granted uint8
	if err := s.conn.QueryRow(ctx, "CHECK GRANT "+grant+" ON "+s.db+"."+table).Scan(&granted); err != nil {
		return err
	}
	if granted != 1 {
		return fmt.Errorf("missing %s permission on %s", grant, table)
	}
	return nil
}

// CheckWriter 校验指定归档任务依赖的表和权限；两种任务独立报告就绪。
func (s *Store) CheckWriter(ctx context.Context, source bool) error {
	if err := s.checkTable(ctx, source); err != nil {
		return err
	}
	table := "events"
	if source {
		table = "source_records"
	}
	return s.checkGrant(ctx, "SELECT, INSERT", table)
}
