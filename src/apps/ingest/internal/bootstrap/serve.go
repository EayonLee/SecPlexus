package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/eventstore"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/router"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/ingestion"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	redisconn "github.com/EayonLee/SecPlexus/src/packages/go/redis"
)

// Serve 在监听前完成依赖预检。信号取消后，先等待工作协程退出，再释放共享连接。
func Serve(ctx context.Context, cfg config.Config, runnerPath string) (outcome error) {
	if err := cfg.ValidateReceive(); err != nil {
		return err
	}
	startup, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	iam, err := iamclient.New("http://"+cfg.IAM.Address(), cfg.IAM.Token)
	if err != nil {
		return err
	}
	defer iam.Close()
	if err := iam.ValidateActions(startup, iamclient.PermissionIAMAuditWrite, iamclient.PermissionIngestEventsRead, iamclient.PermissionIngestEventsReadRaw, iamclient.PermissionIngestEventsDownloadRaw, iamclient.PermissionIngestInputRead, iamclient.PermissionIngestInputWrite, iamclient.PermissionIngestParsingRuleRead, iamclient.PermissionIngestParsingRuleWrite); err != nil {
		return err
	}
	db, err := repository.Open(startup, cfg.PostgreSQL.DSN())
	if err != nil {
		return err
	}
	defer db.Close()
	if err = db.VerifySchema(startup); err != nil {
		return err
	}
	events, err := eventstore.Open(cfg.ClickHouse)
	if err != nil {
		return err
	}
	defer func() { outcome = errors.Join(outcome, events.Close()) }()
	if err = events.CheckSchema(startup); err != nil {
		return err
	}
	if err = events.CheckReadPermissions(startup); err != nil {
		return err
	}
	cache, err := redisconn.Open(startup, cfg.Redis)
	if err != nil {
		return err
	}
	defer func() { outcome = errors.Join(outcome, cache.Close()) }()
	quota, err := observation.NewRateLimiter(cache)
	if err != nil {
		return err
	}
	traffic := observation.NewStore(cache)
	runner, err := vrl.Open(startup, runnerPath)
	if err != nil {
		return err
	}
	defer runner.Close()
	catalog, err := event.LoadCatalog()
	if err != nil {
		return err
	}
	topics, err := kafka.PlatformTopics(cfg.Kafka.Namespace)
	if err != nil {
		return err
	}
	producer, err := kafka.NewPublisher(cfg.Kafka.Brokers, cfg.Kafka.Security)
	if err != nil {
		return err
	}
	defer producer.Close()
	workers := cfg.Pipeline.Workers
	if workers == 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	recv, err := ingestion.NewReceiver(producer, topics, workers, cfg.Pipeline.MaxInFlightBytes)
	if err != nil {
		return err
	}
	recv.Observe(traffic)
	limits := cfg.Input.HTTP
	rules := ingestion.NewRuleCache(catalog, runner, max(limits.BodyBytes, cfg.Input.Syslog.FrameBytes))
	inputs := ingestion.NewHTTPReceiver(db, recv, rules)
	ready := func(ctx context.Context) error {
		if err := db.Ping(ctx); err != nil {
			return err
		}
		return cache.Ping(ctx).Err()
	}
	routes := router.Handler(router.Dependencies{
		Ready: ready, IAM: iam,
		Store: db, Traffic: traffic, Events: events, Catalog: catalog,
		Device:   handler.NewDeviceEvents(inputs, quota, cfg.HTTPBodySlots(), limits.BodyBytes, limits.Rate, limits.Burst),
		Rules:    parsingrule.NewPreviews(runner, catalog, cfg.Preview.SampleBytes, 2),
		Progress: producer.ArchiveProgress(topics),
	})
	server := &http.Server{
		Addr: cfg.App.Address(), Handler: routes,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs, run := errgroup.WithContext(run)
	jobs.Go(func() error { defer cancel(); return httpx.Serve(run, server) })
	jobs.Go(func() error { return ingestion.RunSources(run, cfg.Input, cfg.App.Host, db, recv, rules) })
	jobs.Go(func() error {
		return periodic(run, "audit_delivery", func(c context.Context) error { return service.DeliverAudit(c, db.AuditOutbox(), iam) })
	})
	jobs.Go(func() error { return periodic(run, "observation_flush", traffic.Flush) })
	logging.From(ctx).Info("Starting Ingest HTTP listener", "event", "ingest.starting", "addr", server.Addr)
	err = jobs.Wait()
	final, end := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer end()
	if e := traffic.Flush(final); e != nil {
		logging.From(final).Warn("Could not flush final traffic counts", "event", "ingest.observation.flush_failed", "error", logging.Error(e))
	}
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		return nil
	}
	return err
}

func periodic(ctx context.Context, job string, run func(context.Context) error) error {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var state logging.DependencyState
	for ctx.Err() == nil {
		batch, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := run(batch)
		cancel()
		if ctx.Err() != nil {
			break
		}
		state.Observe(ctx, job, "batch", err)
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
	return nil
}
