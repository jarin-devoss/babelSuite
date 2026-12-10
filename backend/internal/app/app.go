package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/auth"
	"github.com/babelsuite/babelsuite/internal/cachehub"
	"github.com/babelsuite/babelsuite/internal/catalog"
	"github.com/babelsuite/babelsuite/internal/cronjobs"
	"github.com/babelsuite/babelsuite/internal/engine"
	enginewatchers "github.com/babelsuite/babelsuite/internal/engine/watchers"
	"github.com/babelsuite/babelsuite/internal/environments"
	"github.com/babelsuite/babelsuite/internal/execution"
	"github.com/babelsuite/babelsuite/internal/httpserver"
	"github.com/babelsuite/babelsuite/internal/leader"
	"github.com/babelsuite/babelsuite/internal/mocking"
	"github.com/babelsuite/babelsuite/internal/mocking/grpcmock"
	"github.com/babelsuite/babelsuite/internal/platform"
	"github.com/babelsuite/babelsuite/internal/privatefile"
	"github.com/babelsuite/babelsuite/internal/profiles"
	"github.com/babelsuite/babelsuite/internal/runner"
	"github.com/babelsuite/babelsuite/internal/store"
	mongostore "github.com/babelsuite/babelsuite/internal/store/mongo"
	postgresstore "github.com/babelsuite/babelsuite/internal/store/postgres"
	"github.com/babelsuite/babelsuite/internal/suites"
	"github.com/babelsuite/babelsuite/internal/telemetry"
)

// App is a fully wired, ready-to-serve babelSuite server.
// Use New to create one, ServeHTTP to handle requests, and Close to release resources.
type App struct {
	handler            http.Handler
	telemetryPipeline  *telemetry.Pipeline
	cacheLayer         *cachehub.Hub
	primaryStore       store.Store
	executionService   *execution.Service
	environmentService *environments.Service
	grpcMocks          *grpcmock.Server
	cronService        *cronjobs.Service
	stopBackground     context.CancelFunc
}

// New wires all services and returns a ready App. Health endpoints (/healthz, /readyz) are always included.
func New(ctx context.Context, cfg Config) (*App, error) {
	if cfg.JWTSecret == "" {
		return nil, fmt.Errorf("JWTSecret is required")
	}

	driver, err := cfg.databaseDriver()
	if err != nil {
		return nil, err
	}
	primaryStore, err := newPrimaryStore(driver, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}

	telemetryPipeline, err := telemetry.Start(ctx)
	if err != nil {
		_ = primaryStore.Close(ctx)
		return nil, fmt.Errorf("telemetry: %w", err)
	}

	cacheLayer, err := newCacheHub(cfg.Redis)
	if err != nil {
		_ = telemetryPipeline.Shutdown(ctx)
		_ = primaryStore.Close(ctx)
		return nil, fmt.Errorf("cache: %w", err)
	}

	cachedStore := store.WithRedis(primaryStore, cacheLayer, store.CacheConfig{
		WorkspaceTTL: cfg.CacheTTL.workspaceOr(5 * time.Minute),
		FavoritesTTL: cfg.CacheTTL.favoritesOr(2 * time.Minute),
	})

	jwtSvc := auth.NewJWT(cfg.JWTSecret)

	// Platform settings are read here too: the SMTP settings that password-reset
	// mail goes through are edited on the settings page, and read at each request.
	platformBaseStore := platform.NewFileStore(cfg.PlatformSettingsFile)

	authHandler := auth.NewHandler(cachedStore, jwtSvc, auth.Config{
		FrontendURL:         cfg.FrontendURL,
		APIBaseURL:          cfg.APIBaseURL,
		PasswordAuthEnabled: cfg.PasswordAuthEnabled,
		SignUpEnabled:       cfg.SignUpEnabled,
		OIDC:                cfg.OIDC,
		SMTPProvider: func() auth.SMTPConfig {
			settings, err := platformBaseStore.Load()
			if err != nil || settings == nil {
				return auth.SMTPConfig{}
			}
			smtp := settings.Notifications.SMTP
			return auth.SMTPConfig{Host: smtp.Host, Port: smtp.Port, Username: smtp.Username, Password: platform.ResolveSecret(smtp.Password), From: smtp.From}
		},
		TrustedProxyCIDRs: cfg.TrustedProxies,
		RateLimits:        cfg.AuthRateLimits,
	})

	suiteService := suites.NewService()

	agentRuntimeFile := cfg.AgentRuntimeFile
	if agentRuntimeFile == "" {
		agentRuntimeFile = "babelsuite-agents.yaml"
	}
	// These hold registry passwords, tokens and profile secrets. A file an
	// earlier version wrote is readable by everyone until it is tightened.
	privatefile.Secure(cfg.PlatformSettingsFile, cfg.ProfilesFile, agentRuntimeFile)
	var agentRuntimeStore agent.RuntimeStore = agent.NewFileRuntimeStore(agentRuntimeFile)
	if repository, ok := primaryStore.(agent.RuntimeRepository); ok {
		agentRuntimeStore = agent.NewDBRuntimeStore(repository)
	}

	if _, err := platformBaseStore.Load(); err != nil {
		_ = cacheLayer.Close()
		_ = telemetryPipeline.Shutdown(ctx)
		_ = primaryStore.Close(ctx)
		return nil, fmt.Errorf("platform settings: %w", err)
	}
	var platformStore platform.Store = platformBaseStore
	platformStore = platform.WithRedis(platformStore, cacheLayer, cfg.CacheTTL.platformOr(2*time.Minute))

	catalogReader := catalog.WithRedis(
		catalog.NewService(suiteService, platformStore),
		cacheLayer,
		cfg.CacheTTL.catalogOr(45*time.Second),
	)

	// catalogBacked pulls suite content from OCI layers; falls back to the
	// workspace service for suites registered directly (e.g. via the API).
	catalogBacked := newCatalogSuiteReader(catalogReader, platformStore, suiteService)

	mockingService := mocking.NewService(catalogBacked)
	// The secret a suite's gateway presents to the mock engine. The runner puts
	// it into the sidecar's environment; the handler requires it on every call.
	mockToken := mocking.GatewayToken(cfg.MockSharedSecret, cfg.JWTSecret)
	runner.ConfigureSidecarSecrets(mockToken)
	grpcMocks := grpcmock.New(catalogBacked, mockingService, mockToken)

	profileBaseStore := profiles.NewFileStore(cfg.ProfilesFile)
	var profileStore profiles.Store = profileBaseStore
	profileStore = profiles.WithRedis(profileStore, cacheLayer, cfg.CacheTTL.profilesOr(2*time.Minute))
	profileService := profiles.NewService(catalogBacked, profileStore)

	engineStore := engine.NewStore()
	agentRegistry := agent.NewRegistry(agentRuntimeStore)
	executionWatcher := enginewatchers.NewExecutionWatcher(engineStore)
	executionService := execution.NewServiceWithPlatform(profileService, platformStore, executionWatcher)
	executionService.ConfigureMockResetter(mockingService)
	if runtimeStore, ok := primaryStore.(execution.RuntimeStore); ok {
		executionService.ConfigureRuntimeStore(runtimeStore)
	}
	executionService.ConfigureRuntimeCache(cacheLayer, cfg.CacheTTL.executionRuntimeOr(24*time.Hour))

	assignmentCoordinator := agent.NewCoordinator(agentRegistry, executionService)
	if assignmentStore, ok := primaryStore.(agent.AssignmentStore); ok {
		assignmentCoordinator.ConfigureStore(assignmentStore)
	}
	assignmentCoordinator.ConfigureRuntimeCache(cacheLayer, cfg.CacheTTL.executionRuntimeOr(24*time.Hour))
	executionService.ConfigureRemoteWorkers(agentRegistry, assignmentCoordinator)
	assignmentCoordinator.ConfigureMockGateways(executionService)
	executionService.ConfigureAgentSecret(cfg.AgentSharedSecret)

	// The Environments page lists the control plane's Docker itself, and every
	// Kubernetes and remote-agent backend through the backend; a run there is
	// a zombie once the execution service no longer owns it.
	environmentService := environments.NewService(
		environments.WithSources(func() []environments.Source {
			backends := executionService.InventorySources()
			sources := make([]environments.Source, 0, len(backends))
			for _, backend := range backends {
				sources = append(sources, environments.Source{ID: backend.ID, Label: backend.Label, Kind: backend.Kind, Reporter: backend.Reporter})
			}
			return sources
		}),
		environments.WithRunOwner(executionService.RunOwned),
	)

	var cronService *cronjobs.Service
	if cronStore, ok := primaryStore.(cronjobs.Store); ok {
		smtpFn := func() cronjobs.SMTPConfig {
			s, err := platformBaseStore.Load()
			if err != nil || s == nil {
				return cronjobs.SMTPConfig{}
			}
			n := s.Notifications.SMTP
			return cronjobs.SMTPConfig{
				Host:     n.Host,
				Port:     n.Port,
				Username: n.Username,
				Password: platform.ResolveSecret(n.Password),
				From:     n.From,
			}
		}
		cronService = cronjobs.NewService(cronStore, smtpFn, executionService)
	}

	health := buildHealthService(driver, primaryStore, cacheLayer, telemetryPipeline,
		platformBaseStore, profileBaseStore, agentRegistry, executionService, catalogBacked)

	mux := http.NewServeMux()
	health.Register(mux)
	authHandler.Register(mux)
	catalog.NewHandler(catalogReader, cachedStore, jwtSvc).Register(mux)
	engine.NewHandler(engineStore, jwtSvc).Register(mux)
	agent.RegisterGateway(mux, agentRegistry, assignmentCoordinator, cfg.AgentSharedSecret)
	profiles.NewHandler(profileService, jwtSvc).Register(mux)
	suites.NewHandler(newCatalogSuiteHandler(catalogBacked, suiteService), jwtSvc).Register(mux)
	mockingHandler := mocking.NewHandler(mockingService, mockToken)
	mockingHandler.Register(mux)
	mockingHandler.RegisterRelay(mux, cfg.AgentSharedSecret, func(executionID, suiteID, agentID string) bool {
		return assignmentCoordinator.AgentOwnsExecution(agentID, executionID) && executionService.SuiteInScope(executionID, suiteID)
	})
	execution.NewHandler(executionService, engineStore, jwtSvc).Register(mux)
	platformHandler := platform.NewHandler(platformStore, jwtSvc)
	platformHandler.OnRegistrySync(catalogBacked.Refresh)
	platformHandler.Register(mux)
	environments.NewHandler(environmentService, jwtSvc).Register(mux)
	if cronService != nil {
		cronjobs.NewHandler(cronService, jwtSvc).Register(mux)
	}
	mux.Handle("POST /api/v1/telemetry/traces", auth.RequireSession(jwtSvc, auth.VerifyOptions{})(telemetry.NewTraceProxyHandler()))
	mux.Handle("POST /api/v1/telemetry/metrics", auth.RequireSession(jwtSvc, auth.VerifyOptions{})(telemetry.NewMetricsProxyHandler()))

	proxyTrust, err := httpserver.ParseProxyTrust(cfg.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("trusted proxies: %w", err)
	}

	bgCtx, stopBackground := context.WithCancel(context.Background())
	go agentRegistry.Start(bgCtx)
	go catalog.NewRefresher(catalogReader, cfg.CacheTTL.catalogOr(45*time.Second)/2).Start(bgCtx)
	if cronService != nil {
		if err := cronService.Start(bgCtx); err != nil {
			stopBackground()
			return nil, fmt.Errorf("cron: %w", err)
		}
	}

	// Last, once nothing else can stop the start: a generated password is shown
	// only when the account is created, so a start that then failed would leave
	// an account whose password nobody has.
	auth.Seed(ctx, cachedStore, auth.AdminSeed{
		Email:        cfg.AdminEmail,
		Password:     cfg.AdminPassword,
		FrontendURL:  cfg.FrontendURL,
		PasswordAuth: cfg.PasswordAuthEnabled,
	})

	return &App{
		handler:            buildHandler(cfg.FrontendURL, jwtSvc, proxyTrust, mux, cachedStore),
		telemetryPipeline:  telemetryPipeline,
		cacheLayer:         cacheLayer,
		primaryStore:       primaryStore,
		executionService:   executionService,
		environmentService: environmentService,
		grpcMocks:          grpcMocks,
		cronService:        cronService,
		stopBackground:     stopBackground,
	}, nil
}

// ReapLeftovers removes what executions that no control plane drives any more
// left on this host: the containers, networks and volumes of runs whose
// orchestrator is gone, and workspace directories of finished or long-forgotten
// runs. A run a live control plane drives is never touched. It is meant to run
// once, in the background, after the control plane started.
func (a *App) ReapLeftovers(ctx context.Context) {
	if a.environmentService != nil {
		result, err := a.environmentService.ReapZombies(ctx)
		switch {
		case errors.Is(err, environments.ErrDockerUnavailable):
		case err != nil:
			slog.Warn("could not reap what dead runs left behind", "error", err)
		case result.RemovedContainers+result.RemovedNetworks+result.RemovedVolumes > 0:
			slog.Info("reaped what dead runs left behind",
				"containers", result.RemovedContainers, "networks", result.RemovedNetworks, "volumes", result.RemovedVolumes)
		}
	}
	if a.executionService != nil {
		if removed := a.executionService.CleanStaleWorkspaces(); removed > 0 {
			slog.Info("removed workspaces of finished runs", "count", removed)
		}
	}
}

// ServeGRPCMocks serves the suites' gRPC mocks on the listener until Close. A
// suite's gateway forwards every gRPC call of the suite here.
func (a *App) ServeGRPCMocks(listener net.Listener) error {
	return a.grpcMocks.Serve(listener)
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.handler.ServeHTTP(w, r)
}

// Close releases all resources held by the App.
func (a *App) Close(ctx context.Context) error {
	if a.stopBackground != nil {
		a.stopBackground()
	}
	var combined error
	if a.cronService != nil {
		a.cronService.Stop()
	}
	if a.grpcMocks != nil {
		a.grpcMocks.Stop()
	}
	if a.environmentService != nil {
		a.environmentService.Close()
	}
	if a.executionService != nil {
		a.executionService.Close()
	}
	if a.cacheLayer != nil {
		combined = errors.Join(combined, a.cacheLayer.Close())
	}
	if a.telemetryPipeline != nil {
		combined = errors.Join(combined, a.telemetryPipeline.Shutdown(ctx))
	}
	if a.primaryStore != nil {
		combined = errors.Join(combined, a.primaryStore.Close(ctx))
	}
	return combined
}

// OpenElection opens what picks the one control plane that runs. It has its own
// connection to the store, and is used before New, so that a standby loads and
// starts nothing. close ends that connection.
func OpenElection(cfg Config, owner string) (election *leader.Election, close func(context.Context) error, err error) {
	driver, err := cfg.databaseDriver()
	if err != nil {
		return nil, nil, err
	}
	leases, err := newPrimaryStore(driver, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("store: %w", err)
	}
	return leader.New(leases, owner), leases.Close, nil
}

// newPrimaryStore opens the datastore the driver names.
func newPrimaryStore(driver string, cfg Config) (store.Store, error) {
	if driver == DriverPostgres {
		return postgresstore.New(cfg.PostgresURL)
	}
	return newMongoStore(cfg)
}

func newMongoStore(cfg Config) (store.Store, error) {
	uri := cfg.MongoURI
	if uri == "" {
		uri = "mongodb://localhost:27017"
	}
	db := cfg.MongoDB
	if db == "" {
		db = "babelsuite"
	}
	return mongostore.New(uri, db)
}

func newCacheHub(rc *RedisConfig) (*cachehub.Hub, error) {
	if rc == nil || rc.Addr == "" {
		return &cachehub.Hub{}, nil
	}
	prefix := rc.Prefix
	if prefix == "" {
		prefix = "babelsuite"
	}
	return cachehub.New(cachehub.Options{
		Address:  rc.Addr,
		Password: rc.Password,
		DB:       rc.DB,
		Prefix:   prefix,
	})
}

func buildHandler(frontendURL string, jwt *auth.JWTService, trust *httpserver.ProxyTrust, mux http.Handler, auditWriter httpserver.AuditWriter) http.Handler {
	metrics := httpserver.NewHTTPMetrics()
	return httpserver.Chain(
		mux,
		httpserver.RecoveryMiddleware(),
		httpserver.SecurityHeadersMiddleware(trust),
		corsMiddleware(frontendURL),
		httpserver.CSRFMiddleware(),
		httpserver.BodyLimitMiddleware(10*1024*1024, map[string]int64{
			// A step's export can be as large as the local backend allows; the
			// JSON envelope and a little headroom add to that.
			"/artifacts": runner.MaxArtifactBytes + 1<<20,
		}),
		httpserver.RequestIDMiddleware(),
		auth.PopulateSession(jwt, auth.VerifyOptions{}),
		telemetry.WrapHTTP,
		httpserver.TraceContextMiddleware(),
		metrics.Middleware(),
		httpserver.AuditMiddleware(auditWriter),
	)
}

func corsMiddleware(frontendURL string) httpserver.Middleware {
	return func(next http.Handler) http.Handler {
		if next == nil {
			next = http.NotFoundHandler()
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin != "" && frontendURL != "" {
				if origin != frontendURL {
					http.Error(w, "CORS origin not allowed", http.StatusForbidden)
					return
				}
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-Id, Traceparent, Tracestate, Baggage, Cache-Control, Last-Event-ID")
				w.Header().Set("Vary", "Origin")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
