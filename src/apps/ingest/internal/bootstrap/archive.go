package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/eventstore"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/archive"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// StoreEvents 运行独立归档进程。事件和原文各有消费组及就绪状态。
func StoreEvents(ctx context.Context, cfg config.Config, store *eventstore.Store) error {
	catalog, err := event.LoadCatalog()
	if err != nil {
		return err
	}
	publisher, err := kafka.NewPublisher(cfg.Kafka.Brokers, cfg.Kafka.Security)
	if err != nil {
		return err
	}
	defer publisher.Close()
	events, err := archive.New(cfg, store, catalog, publisher, false)
	if err != nil {
		return err
	}
	sources, err := archive.New(cfg, store, catalog, publisher, true)
	if err != nil {
		return err
	}
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", cfg.Events.HealthPort))
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, _ *http.Request) {
		a, b := events.Ready(), sources.Ready()
		w.Header().Set("Content-Type", "application/json")
		if !a || !b {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"events": a, "source_records": b})
	})
	server := http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	group, run := errgroup.WithContext(ctx)
	group.Go(func() error { events.Run(run); return nil })
	group.Go(func() error { sources.Run(run); return nil })
	group.Go(func() error {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	})
	group.Go(func() error { <-run.Done(); return server.Close() })
	logging.From(ctx).InfoContext(ctx, "Starting event storage", "event", "ingest.events.store_starting", "health_port", cfg.Events.HealthPort)
	err = group.Wait()
	logging.From(ctx).InfoContext(ctx, "Stopped event storage", "event", "ingest.events.store_stopped")
	return err
}
