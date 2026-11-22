// Command fleetstream runs the robotaxi fleet platform. Each role can run as
// its own process against Kafka, or all together in one process for local dev.
//
//	fleetstream -role=all       -bus=memory   # zero-infra demo
//	fleetstream -role=dispatcher -bus=kafka -brokers=localhost:9092
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/egetaslicay/fleetstream/internal/bus"
	"github.com/egetaslicay/fleetstream/internal/copilot"
	"github.com/egetaslicay/fleetstream/internal/dispatch"
	"github.com/egetaslicay/fleetstream/internal/events"
	"github.com/egetaslicay/fleetstream/internal/gateway"
	"github.com/egetaslicay/fleetstream/internal/sim"
)

func main() {
	role := flag.String("role", "all", "simulator | dispatcher | gateway | copilot | all")
	busKind := flag.String("bus", "memory", "memory | kafka")
	brokers := flag.String("brokers", env("KAFKA_BROKERS", "localhost:9092"), "comma-separated Kafka brokers")
	addr := flag.String("addr", ":8080", "gateway listen address")
	vehicles := flag.Int("vehicles", 40, "simulated fleet size")
	rpm := flag.Float64("rpm", 45, "simulated ride requests per minute")
	scale := flag.Float64("timescale", 10, "simulation speed-up")
	copilotMode := flag.String("copilot", "auto", "incident summarizer: auto | claude | rules (auto uses Claude when ANTHROPIC_API_KEY is set)")
	model := flag.String("model", env("COPILOT_MODEL", "claude-opus-5-5"), "Claude model for the copilot")
	flag.Parse()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var b bus.Bus
	switch *busKind {
	case "memory":
		if *role != "all" {
			slog.Error("memory bus only works with -role=all")
			os.Exit(2)
		}
		b = bus.NewMemory()
	case "kafka":
		k := bus.NewKafka(strings.Split(*brokers, ","))
		if err := k.EnsureTopics(ctx, events.AllTopics, 6, 1); err != nil {
			slog.Error("ensure topics", "err", err)
			os.Exit(1)
		}
		b = k
	default:
		slog.Error("unknown bus", "bus", *busKind)
		os.Exit(2)
	}
	defer b.Close()

	run := func(name string) bool { return *role == "all" || *role == name }
	var wg sync.WaitGroup
	start := func(name string, f func()) {
		wg.Add(1)
		go func() { defer wg.Done(); slog.Info("starting", "component", name); f() }()
	}

	if run("gateway") {
		gw := &gateway.Gateway{Bus: b, Group: env("GATEWAY_GROUP", "ops-gateway")}
		start("gateway-consumer", func() { gw.Consume(ctx) })
		srv := &http.Server{Addr: *addr, Handler: gw.Handler(), ReadHeaderTimeout: 5 * time.Second}
		start("http", func() {
			slog.Info("ops console", "url", "http://localhost"+*addr)
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("http", "err", err)
				stop()
			}
		})
		go func() {
			<-ctx.Done()
			sc, c := context.WithTimeout(context.Background(), 3*time.Second)
			defer c()
			srv.Shutdown(sc)
		}()
	}
	if run("dispatcher") {
		svc := &dispatch.Service{Bus: b, Engine: dispatch.NewEngine(dispatch.DefaultConfig())}
		start("dispatcher", func() { svc.Run(ctx) })
	}
	if run("copilot") {
		var sum copilot.Summarizer = copilot.Rules{}
		if *copilotMode == "claude" || (*copilotMode == "auto" && os.Getenv("ANTHROPIC_API_KEY") != "") {
			client := anthropic.NewClient() // reads ANTHROPIC_API_KEY
			sum = &copilot.Claude{Client: &client, Model: *model}
		}
		svc := &copilot.Service{Bus: b, Summarizer: sum}
		start("copilot", func() { svc.Run(ctx) })
	}
	if run("simulator") {
		cfg := sim.DefaultConfig()
		cfg.Vehicles, cfg.RidesPerMinute, cfg.TimeScale = *vehicles, *rpm, *scale
		// Give consumers a moment to subscribe before the first events fly.
		time.Sleep(300 * time.Millisecond)
		start("simulator", func() { sim.New(cfg, b).Run(ctx) })
	}
	wg.Wait()
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
