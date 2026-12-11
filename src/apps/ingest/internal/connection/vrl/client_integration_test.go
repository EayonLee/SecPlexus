//go:build integration && ingest_vrl_runner

package vrl

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRunnerPreservesCandidateOrderAndPrecision(t *testing.T) {
	client := openTestRunner(t)
	program, err := client.Compile(t.Context(), `. = [{"id": 9007199254740993, "received_at": %received_at}, true, {"text": .message}]`, 64)
	if err != nil {
		t.Fatal(err)
	}
	results, err := program.Execute(t.Context(), []Record{
		{Message: []byte("样例"), ReceivedAtMS: 1787000000000},
		{Message: []byte{0xff}},
		{Message: bytes.Repeat([]byte("x"), 65)},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := results[0].Candidates
	if len(got) != 3 || got[0].Type != "candidate" || got[1].Type != "invalid_candidate" || got[2].Type != "candidate" {
		t.Fatalf("candidate order = %+v", got)
	}
	if string(got[0].Fields) != `{"id":9007199254740993,"received_at":1787000000000}` || string(got[2].Fields) != `{"text":"样例"}` {
		t.Fatalf("candidate JSON = %s, %s", got[0].Fields, got[2].Fields)
	}
	if results[1].Code != "invalid_encoding" || results[2].Code != "message_too_large" {
		t.Fatalf("parse errors = %q, %q", results[1].Code, results[2].Code)
	}
}

func TestRunnerCompilesBuiltInSkyeyeScripts(t *testing.T) {
	client := openTestRunner(t)
	root := filepath.Join("..", "..", "..", "schema", "parsing_rules")
	cases := []struct {
		script string
		record string
	}{
		{"skyeye-network.vrl", "testdata/skyeye/kafka-json/http-post-ipv6.input.log"},
		{"skyeye-nds-syslog.vrl", "testdata/skyeye/syslog-kv/weblog.input.log"},
	}
	for _, tc := range cases {
		t.Run(tc.script, func(t *testing.T) {
			source, err := os.ReadFile(filepath.Join(root, tc.script))
			if err != nil {
				t.Fatal(err)
			}
			message, err := os.ReadFile(filepath.Join(root, tc.record))
			if err != nil {
				t.Fatal(err)
			}
			program, err := client.Compile(t.Context(), string(source), 65536)
			if err != nil {
				t.Fatal(err)
			}
			results, err := program.Execute(t.Context(), []Record{{Message: message, ReceivedAtMS: 1787000000000}})
			if err != nil {
				t.Fatal(err)
			}
			if len(results) != 1 || len(results[0].Candidates) != 1 || results[0].Candidates[0].Type != "candidate" ||
				!bytes.Contains(results[0].Candidates[0].Fields, []byte(`"class_uid":4002`)) {
				t.Fatalf("built-in rule result = %+v", results)
			}
		})
	}
}

func TestRunnerReportsDiagnosticsAndRecoversAfterExit(t *testing.T) {
	client := openTestRunner(t)
	_, err := client.Compile(t.Context(), ". = unknown_function()", 1024)
	var compileErr *CompileError
	if !errors.As(err, &compileErr) || compileErr.Code != "invalid_script" || len(compileErr.Diagnostics) == 0 {
		t.Fatalf("invalid script error = %v", err)
	}
	program, err := client.Compile(t.Context(), `. = {"message": .message}`, 1024)
	if err != nil {
		t.Fatal(err)
	}
	// 主动终止真实子进程，验证传输故障和脚本错误的分类。
	if err := client.child.command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	input := []Record{{Message: []byte("example")}}
	if _, err := program.Execute(t.Context(), input); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("failed process classification = %v", err)
	}
	results, err := program.Execute(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if string(results[0].Candidates[0].Fields) != `{"message":"example"}` {
		t.Fatalf("recovered results = %+v", results)
	}
}

func openTestRunner(t *testing.T) *Client {
	t.Helper()
	executable := os.Getenv("SPX_TEST_VRL_RUNNER")
	if executable == "" {
		t.Fatal("SPX_TEST_VRL_RUNNER must point to the built Ingest VRL runner")
	}
	client, err := Open(t.Context(), executable)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}
