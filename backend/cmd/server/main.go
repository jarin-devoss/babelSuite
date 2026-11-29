package main

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/babelsuite/babelsuite/internal/app"
	"github.com/babelsuite/babelsuite/internal/envloader"
	"github.com/babelsuite/babelsuite/internal/runner"
	"github.com/babelsuite/babelsuite/internal/telemetry"
	"github.com/google/uuid"
	sdkresource "go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

func main() {
	envloader.Load(".env", "../.env")
	telemetry.InitDefaultLogger(telemetry.NewLogger(nil))

	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}

	addr := envOr("PORT", "8090")
	if !strings.Contains(addr, ":") {
		addr = ":" + addr
	}
	// A suite's gateway proxies mocks back to this process from inside its
	// container, so it has to be told the port this one listens on.
	if os.Getenv("BABELSUITE_ENGINE_ADDR") == "" {
		if _, port, err := net.SplitHostPort(addr); err == nil && port != "" {
			_ = os.Setenv("BABELSUITE_ENGINE_ADDR", "host.docker.internal:"+port)
		}
	}

	// Bind before anything else, so a taken port stops the server at once and a
	// standby can answer its probes.
	httpListener, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("could not listen", "addr", addr, "error", err)
		os.Exit(1)
	}

	handler := &front{}
	server := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: durationOr("HTTP_READ_HEADER_TIMEOUT", 5*time.Second),
		ReadTimeout:       durationOr("HTTP_READ_TIMEOUT", 30*time.Second),
		WriteTimeout:      durationOr("HTTP_WRITE_TIMEOUT", 2*time.Minute),
		IdleTimeout:       durationOr("HTTP_IDLE_TIMEOUT", 2*time.Minute),
		MaxHeaderBytes:    1 << 14,
	}

	stopped, stopListening := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopListening()
	go func() {
		if err := server.Serve(httpListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	// One control plane runs per store: see package leader.
	election, closeElection, err := app.OpenElection(cfg, instanceName())
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = closeElection(context.Background()) }()
	if err := election.Acquire(stopped, func(holder string) {
		handler.waitingFor(holder)
		slog.Info("standing by: another control plane is running", "holder", holder)
	}); err != nil {
		return // stopped while standing by
	}
	handler.waitingFor("")

	keeping, stopKeeping := context.WithCancel(context.Background())
	defer stopKeeping()
	go func() {
		if err := election.Keep(keeping); err != nil {
			// Another control plane may be running now. Two must not, and what
			// this one holds in memory cannot be handed over.
			slog.Error("stopping", "error", err)
			os.Exit(1)
		}
	}()
	release := func() {
		stopKeeping()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := election.Release(ctx); err != nil {
			slog.Warn("could not release the control plane lease; a standby waits for it to run out", "error", err)
		}
	}

	a, err := app.New(context.Background(), cfg)
	if err != nil {
		release()
		log.Fatal(err)
	}
	telemetry.InitDefaultLogger(telemetry.NewLogger(nil))

	if telemetry.PrometheusEnabled() {
		res, _ := sdkresource.New(context.Background(),
			sdkresource.WithTelemetrySDK(),
			sdkresource.WithAttributes(semconv.ServiceNameKey.String("babelsuite-backend")),
		)
		if stopMetrics, err := telemetry.StartPrometheusMetrics(context.Background(), res); err != nil {
			log.Printf("metrics: %v", err)
		} else {
			defer stopMetrics()
		}
	}
	handler.serve(a)

	// gRPC mocks: a suite's gateway forwards every gRPC call of the suite to this
	// listener, on a port of its own because gRPC is HTTP/2 and the API's server
	// is not told to speak it without TLS.
	grpcPort := envOr("BABELSUITE_GRPC_MOCK_PORT", runner.DefaultGRPCMockPort)
	if os.Getenv("BABELSUITE_ENGINE_GRPC_ADDR") == "" {
		_ = os.Setenv("BABELSUITE_ENGINE_GRPC_ADDR", "host.docker.internal:"+grpcPort)
	}
	if listener, err := net.Listen("tcp", ":"+grpcPort); err != nil {
		slog.Error("gRPC mocks are unavailable: could not listen", "port", grpcPort, "error", err)
	} else {
		go func() {
			if err := a.ServeGRPCMocks(listener); err != nil {
				slog.Error("gRPC mock server stopped", "error", err)
			}
		}()
		slog.Info("gRPC mocks listening", "port", grpcPort)
	}

	if os.Getenv("BABELSUITE_REAP_ON_START") != "false" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			a.ReapLeftovers(ctx)
		}()
	}

	// Said only now that requests are answered by the control plane.
	slog.Info("babelsuite server listening", "addr", addr)
	<-stopped.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// At once with closing the control plane: an open log stream would otherwise
	// use up the time before any run was stopped.
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Error("server shutdown", "error", err)
		}
	}()
	if err := a.Close(shutdownCtx); err != nil {
		slog.Error("control plane shutdown", "error", err)
	}
	// What this one ran has stopped and is saved, so a standby may take over.
	release()
	<-drained
}

// instanceName tells control planes apart in the lease and in a standby's log.
func instanceName() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "control-plane"
	}
	return host + "-" + uuid.NewString()[:8]
}
