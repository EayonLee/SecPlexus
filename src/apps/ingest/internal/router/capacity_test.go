//go:build integration && ingest_vrl_runner && capacity && (linux || darwin)

package router

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"golang.org/x/sync/errgroup"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
)

var capacityRecords = flag.Int("ingest.records", 1000, "HTTP requests measured per service per round")

const concurrency = 8
const warm = 64

type measurement struct {
	Throughput     float64 `json:"requests_per_second"`
	P99MS          float64 `json:"p99_ms"`
	RSSKiB         int     `json:"peak_sampled_process_tree_rss_kib"`
	MainRSSKiB     int     `json:"main_process_rss_at_peak_kib"`
	ChildrenRSSKiB int     `json:"child_processes_rss_at_peak_kib"`
}

func TestHTTPServiceCapacity(t *testing.T) {
	records := *capacityRecords
	if records < 1000 || records > 25000 {
		t.Fatal("ingest.records must be between 1000 and 25000")
	}
	bins := map[string]string{"iam": os.Getenv("SPX_BENCH_IAM"), "rust": os.Getenv("SPX_BENCH_BASELINE"), "go": os.Getenv("SPX_BENCH_CANDIDATE"), "runner": os.Getenv("SPX_TEST_VRL_RUNNER")}
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"SPX_TEST_POSTGRESQL_URL", "SPX_TEST_REDIS_URL", "SPX_TEST_KAFKA_BROKERS", "SPX_TEST_CLICKHOUSE_URL"} {
		if os.Getenv(k) == "" {
			t.Fatalf("missing %s", k)
		}
	}
	if bins["go"] == bins["rust"] {
		t.Fatal("two distinct executables required")
	}
	for n, p := range bins {
		if !filepath.IsAbs(p) {
			t.Fatalf("absolute %s path required", n)
		}
		f, e := os.Open(p)
		if e != nil {
			t.Fatal(e)
		}
		h := sha256.New()
		_, e = io.Copy(h, f)
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
		t.Logf("%s SHA256 %x", n, h.Sum(nil))
	}
	t.Logf("host=%s/%s cpus=%d records=%d workers=%d warmup=%d", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), records, concurrency, warm)
	results := map[string][]measurement{}
	for i := range 3 {
		order := []string{"rust", "go"}
		if i%2 == 1 {
			slices.Reverse(order)
		}
		for _, n := range order {
			if !t.Run(fmt.Sprintf("round-%d/%s", i+1, n), func(t *testing.T) {
				r := capacityRound(t, n, root, bins, records)
				j, _ := json.Marshal(r)
				t.Log(string(j))
				results[n] = append(results[n], r)
			}) {
				t.FailNow()
			}
		}
	}
	if len(results["go"]) != 3 || len(results["rust"]) != 3 {
		t.Fatal("Capacity acceptance requires all three matched rounds")
	}
	median := func(n string, f func(measurement) float64) float64 {
		var v []float64
		for _, r := range results[n] {
			v = append(v, f(r))
		}
		slices.Sort(v)
		return v[1]
	}
	for _, g := range []struct {
		n  string
		f  func(measurement) float64
		ok func(float64) bool
	}{
		{"throughput", func(r measurement) float64 { return r.Throughput }, func(v float64) bool { return v >= 0.90 }},
		{"p99", func(r measurement) float64 { return r.P99MS }, func(v float64) bool { return v <= 1.15 }},
		{"sampled_rss", func(r measurement) float64 { return float64(r.RSSKiB) }, func(v float64) bool { return v <= 1.20 }},
	} {
		v := median("go", g.f) / median("rust", g.f)
		t.Logf("%s candidate/baseline %.4f", g.n, v)
		if !g.ok(v) {
			t.Errorf("%s outside migration budget", g.n)
		}
	}
}

func capacityRound(t *testing.T, n, root string, bins map[string]string, records int) measurement {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	dsn := testutil.PostgreSQL(t, ctx)
	pg, e := url.Parse(dsn)
	if e != nil {
		t.Fatal("invalid PostgreSQL URL")
	}
	ro, e := redis.ParseURL(os.Getenv("SPX_TEST_REDIS_URL"))
	if e != nil {
		t.Fatal("invalid Redis URL")
	}
	ch := testutil.ClickHouse(t)
	nonce := func() string { return strings.ReplaceAll(uuid.NewString(), "-", "") }
	secret, _ := pg.User.Password()
	ns := "spx-bench-" + nonce()
	env := map[string]string{"SPX_POSTGRESQL_HOST": pg.Hostname(), "SPX_POSTGRESQL_PORT": pg.Port(), "SPX_POSTGRESQL_DATABASE": strings.TrimPrefix(pg.Path, "/"), "SPX_POSTGRESQL_USER": pg.User.Username(), "SPX_POSTGRESQL_PASSWORD": secret, "SPX_POSTGRESQL_SSLMODE": pg.Query().Get("sslmode"),
		"SPX_REDIS_DB": strconv.Itoa(ro.DB), "SPX_REDIS_USER": ro.Username, "SPX_REDIS_PASSWORD": ro.Password, "SPX_REDIS_TLS": strconv.FormatBool(ro.TLSConfig != nil),
		"SPX_CLICKHOUSE_HOST": ch.Host, "SPX_CLICKHOUSE_PORT": strconv.Itoa(ch.Port), "SPX_CLICKHOUSE_DATABASE": ch.Database, "SPX_CLICKHOUSE_USERNAME": ch.Username, "SPX_CLICKHOUSE_PASSWORD": ch.Password, "SPX_CLICKHOUSE_TLS": strconv.FormatBool(ch.TLS),
		"SPX_KAFKA_NAMESPACE": ns, "SPX_KAFKA_BROKERS": os.Getenv("SPX_TEST_KAFKA_BROKERS"), "SPX_KAFKA_SECURITY_PROTOCOL": "plaintext", "SPX_IAM_BOOTSTRAP_USERNAME": "bench" + nonce()[:10], "SPX_IAM_BOOTSTRAP_PASSWORD": nonce() + "!aA1", "SPX_CONSOLE_IAM_TOKEN": nonce(), "SPX_INGEST_IAM_TOKEN": nonce(), "SPX_IAM_CSRF_KEY": nonce(),
		"SPX_INGEST_HTTP_RATE_PER_SEC": "100000", "SPX_INGEST_HTTP_RATE_BURST": "100000", "SPX_INGEST_HTTP_MAX_BODY_BYTES": "65536", "SPX_INGEST_HTTP_MAX_CONCURRENT_REQUESTS": "16", "SPX_INGEST_WORKERS": "8", "SPX_INGEST_LOG_FILE": "", "SPX_IAM_LOG_FILE": "", "SPX_INGEST_LOG_LEVEL": "warn", "SPX_IAM_LOG_LEVEL": "warn"}
	if env["SPX_POSTGRESQL_SSLMODE"] == "" {
		env["SPX_POSTGRESQL_SSLMODE"] = "prefer"
	}
	if env["SPX_POSTGRESQL_PORT"] == "" {
		env["SPX_POSTGRESQL_PORT"] = "5432"
	}
	env["SPX_REDIS_HOST"], env["SPX_REDIS_PORT"], e = net.SplitHostPort(ro.Addr)
	if e != nil {
		t.Fatal(e)
	}
	tmp := t.TempDir()
	cmd := func(name, app, verb string, extra ...string) *exec.Cmd {
		args := append([]string{verb, "--config", filepath.Join(root, "src/apps", app, "config.yaml")}, extra...)
		c := exec.CommandContext(ctx, bins[name], args...)
		c.Dir = tmp
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "SPX_") && !strings.HasPrefix(v, "NEXT_PUBLIC_") {
				c.Env = append(c.Env, v)
			}
		}
		for k, v := range env {
			c.Env = append(c.Env, k+"="+v)
		}
		return c
	}
	setup := func(name, app, verb string) {
		t.Helper()
		if output, e := cmd(name, app, verb).CombinedOutput(); e != nil {
			t.Fatalf("%s %s: %v: %s", name, verb, e, output)
		}
	}
	setup("iam", "iam", "migrate")
	setup("iam", "iam", "initialize-administrator")
	setup(n, "ingest", "migrate")
	setup(n, "ingest", "migrate-event-store")
	topics, e := kafka.PlatformTopics(ns)
	if e != nil {
		t.Fatal(e)
	}
	reader := openTopics(t, ctx, strings.Split(env["SPX_KAFKA_BROKERS"], ","), topics)
	db, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal("connect to isolated benchmark database")
	}
	defer db.Close(ctx)
	input, rule := uuid.New(), uuid.New()
	token := "spx_" + nonce()
	raw := []byte(`{"ip":"192.0.2.50"}`)
	_, e = db.Exec(ctx, `INSERT INTO ingest.parsing_rules(id,name,vendor_name,product_name,rule_definition,samples) VALUES ($1,'capacity','Fixture','Source',$2,ARRAY[$3::text])`, rule, wireRuleDefinition, string(raw))
	if e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256([]byte(token))
	_, e = db.Exec(ctx, `INSERT INTO ingest.inputs(id,name,protocol,parsing_rule_id,configuration,enabled) VALUES ($1,'capacity','http',$2,jsonb_build_object('token_sha256',$3::text,'raw_retention','{"enabled":true,"days":1,"max_bytes":512}'::jsonb),true)`, input, rule, hex.EncodeToString(digest[:]))
	if e != nil {
		t.Fatal(e)
	}
	minute := time.Now().Unix() / 60
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		r := redis.NewClient(ro)
		defer r.Close()
		keys := []string{"spx:ingest:rate:" + input.String(), "spx:ingest:diagnostics:" + input.String()}
		for m := minute; m <= time.Now().Unix()/60; m++ {
			keys = append(keys, fmt.Sprintf("spx:ingest:traffic:%s:%d", input, m))
		}
		if e := r.Del(c, keys...).Err(); e != nil {
			t.Error(e)
		}
	})
	port := func() string {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	}
	env["SPX_IAM_PORT"] = port()
	env["SPX_IAM_HOST"] = "127.0.0.1"
	base := "http://127.0.0.1:"
	stopIAM := capacityServe(t, ctx, cmd("iam", "iam", "serve"), base+env["SPX_IAM_PORT"])
	defer stopIAM()
	env["SPX_INGEST_PORT"] = port()
	base += env["SPX_INGEST_PORT"]
	var extra []string
	if n == "go" {
		extra = []string{"--runner", bins["runner"]}
	}
	server := cmd(n, "ingest", "serve", extra...)
	stopIngest := capacityServe(t, ctx, server, base)
	defer stopIngest()
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: concurrency}, Timeout: 10 * time.Second}
	defer client.CloseIdleConnections()
	send := func() error {
		r, e := http.NewRequestWithContext(ctx, "POST", base+"/api/v1/ingest/events/"+input.String(), bytes.NewReader(raw))
		if e != nil {
			return e
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		resp, e := client.Do(r)
		if e != nil {
			return e
		}
		defer resp.Body.Close()
		var ack struct{ Accepted, Rejected int }
		if e = json.NewDecoder(resp.Body).Decode(&ack); e != nil || resp.StatusCode != 202 || ack.Accepted != 1 || ack.Rejected != 0 {
			return fmt.Errorf("unexpected HTTP %d receipt", resp.StatusCode)
		}
		return nil
	}
	for range warm {
		if e := send(); e != nil {
			t.Fatal(e)
		}
	}
	result := measureHTTP(t, ctx, server.Process.Pid, send, records)
	checkOutput(t, ctx, reader, topics, raw, records)
	return result
}

func capacityServe(t *testing.T, ctx context.Context, c *exec.Cmd, base string) func() {
	t.Helper()
	var diagnostics bytes.Buffer
	c.Stdout = &diagnostics
	c.Stderr = &diagnostics
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() { waitErr = c.Wait(); close(done) }()
	stop := func() {
		_ = c.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = c.Process.Kill()
			<-done
			t.Error("capacity process failed to stop gracefully")
		}
	}
	ready, end := context.WithTimeout(ctx, 30*time.Second)
	defer end()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	var lastStatus int
	for {
		select {
		case <-done:
			t.Fatalf("%s stopped before readiness (%v): %s", filepath.Base(c.Path), waitErr, diagnostics.String())
		case <-ready.Done():
			stop()
			t.Fatalf("%s did not become ready (last HTTP status %d): %s", filepath.Base(c.Path), lastStatus, diagnostics.String())
		case <-ticker.C:
			r, e := http.NewRequestWithContext(ready, http.MethodGet, base+"/health/ready", nil)
			if e != nil {
				stop()
				t.Fatal(e)
			}
			resp, e := client.Do(r)
			if e == nil {
				resp.Body.Close()
				lastStatus = resp.StatusCode
				if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
					return stop
				}
			}
		}
	}
}

func checkOutput(t *testing.T, ctx context.Context, reader *kgo.Client, topics kafka.Topics, raw []byte, records int) {
	t.Helper()
	// 新建主题仅有一个分区。核对日志高水位，防止漏读尾部重复或诊断记录。
	req := kmsg.NewPtrListOffsetsRequest()
	want := map[string]int64{topics.Events: int64(warm + records), topics.SourceRecords: int64(warm + records), topics.Failures: 0}
	for topic := range want {
		part := kmsg.NewListOffsetsRequestTopicPartition()
		part.Partition = 0
		part.Timestamp = -1
		req.Topics = append(req.Topics, kmsg.ListOffsetsRequestTopic{Topic: topic, Partitions: []kmsg.ListOffsetsRequestTopicPartition{part}})
	}
	ends, e := req.RequestWith(ctx, reader)
	if e != nil {
		t.Fatal(e)
	}
	if len(ends.Topics) != len(want) {
		t.Fatal("missing topic end offsets")
	}
	for _, topic := range ends.Topics {
		if len(topic.Partitions) != 1 {
			t.Fatal("unexpected topic partitions")
		}
		p := topic.Partitions[0]
		expected, ok := want[topic.Topic]
		if !ok || p.ErrorCode != 0 || p.Offset != expected {
			t.Fatalf("unexpected Kafka high watermark: got %d, want %d (%v)", p.Offset, expected, kerr.ErrorForCode(p.ErrorCode))
		}
	}
	seen, originals := map[string]bool{}, map[string]bool{}
	expected := warm + records
	for len(seen) < expected || len(originals) < expected {
		batch := reader.PollFetches(ctx)
		if e := batch.Err(); e != nil {
			t.Fatal(e)
		}
		batch.EachRecord(func(r *kgo.Record) {
			var obj struct {
				ID   string `json:"source_record_id"`
				Raw  []byte `json:"raw_data"`
				Meta struct {
					SPX struct {
						ID string `json:"source_record_id"`
					} `json:"spx"`
				} `json:"metadata"`
			}
			if e := json.Unmarshal(r.Value, &obj); e != nil {
				t.Fatal(e)
			}
			if r.Topic == topics.Events {
				id := obj.Meta.SPX.ID
				if id == "" || seen[id] {
					t.Fatal("missing or duplicate Event source ID")
				}
				seen[id] = true
			} else {
				if obj.ID == "" || originals[obj.ID] || !bytes.Equal(obj.Raw, raw) {
					t.Fatal("invalid retained source record")
				}
				originals[obj.ID] = true
			}
		})
	}
	if !maps.Equal(originals, seen) || len(seen) != expected {
		t.Fatal("HTTP confirmations disagree with Kafka output")
	}
}

// sampleRSS 合计被测服务及其后代的常驻页，覆盖 Go 进程启动的 VRL 执行器。
func sampleRSS(ctx context.Context, pid int) (int, int, error) {
	out, e := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=,rss=").Output()
	if e != nil {
		return 0, 0, e
	}
	sum := 0
	children := map[int][]int{}
	rss := map[int]int{}
	for line := range strings.SplitSeq(string(out), "\n") {
		var p, pp, kib int
		if _, e := fmt.Sscan(line, &p, &pp, &kib); e == nil {
			children[pp] = append(children[pp], p)
			rss[p] = kib
		}
	}
	if rss[pid] <= 0 {
		return 0, 0, fmt.Errorf("no RSS for service process")
	}
	queue := []int{pid}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		sum += rss[p]
		queue = append(queue, children[p]...)
	}
	return sum, rss[pid], nil
}

func measureHTTP(t *testing.T, ctx context.Context, pid int, send func() error, records int) measurement {
	t.Helper()
	peak, mainAtPeak, e := sampleRSS(ctx, pid)
	if e != nil {
		t.Fatal(e)
	}
	monitor, stop := context.WithCancel(ctx)
	sampling, monitor := errgroup.WithContext(monitor)
	sampling.Go(func() error {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-monitor.Done():
				return nil
			case <-ticker.C:
				rss, parent, e := sampleRSS(ctx, pid)
				if e != nil {
					return e
				}
				if rss > peak {
					peak, mainAtPeak = rss, parent
				}
			}
		}
	})
	delays := make([]time.Duration, records)
	var index atomic.Int64
	jobs, active := errgroup.WithContext(ctx)
	begin := time.Now()
	for range concurrency {
		jobs.Go(func() error {
			for active.Err() == nil {
				i := int(index.Add(1) - 1)
				if i >= records {
					return nil
				}
				started := time.Now()
				if e := send(); e != nil {
					return e
				}
				delays[i] = time.Since(started)
			}
			return active.Err()
		})
	}
	deliveryErr := jobs.Wait()
	elapsed := time.Since(begin)
	stop()
	sampleErr := sampling.Wait()
	if deliveryErr != nil {
		t.Fatal(deliveryErr)
	}
	if sampleErr != nil {
		t.Fatal(sampleErr)
	}
	slices.Sort(delays)
	return measurement{float64(records) / elapsed.Seconds(), float64(delays[(99*records+99)/100-1]) / float64(time.Millisecond), peak, mainAtPeak, peak - mainAtPeak}
}
