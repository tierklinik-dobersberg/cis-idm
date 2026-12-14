package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/bufbuild/protovalidate-go"
	"github.com/tierklinik-dobersberg/apis/pkg/discovery"
	"github.com/tierklinik-dobersberg/apis/pkg/discovery/consuldiscover"
	"github.com/tierklinik-dobersberg/apis/pkg/discovery/wellknown"
	"github.com/tierklinik-dobersberg/apis/pkg/log"
	"github.com/tierklinik-dobersberg/cis-idm/internal/app"
	"github.com/tierklinik-dobersberg/cis-idm/internal/bootstrap"
	"github.com/tierklinik-dobersberg/cis-idm/internal/cache"
	"github.com/tierklinik-dobersberg/cis-idm/internal/common"
	"github.com/tierklinik-dobersberg/cis-idm/internal/config"
	"github.com/tierklinik-dobersberg/cis-idm/internal/lifecycle"
	"github.com/tierklinik-dobersberg/cis-idm/internal/logging"
	"github.com/tierklinik-dobersberg/cis-idm/internal/mailer"
	"github.com/tierklinik-dobersberg/cis-idm/internal/policy"
	"github.com/tierklinik-dobersberg/cis-idm/internal/repo"
	"github.com/tierklinik-dobersberg/cis-idm/internal/sms"
	"github.com/tierklinik-dobersberg/cis-idm/internal/tmpl"
)

// deregisterTimeout is the maximum time to wait for the service catalog when
// deregistering during shutdown.
const deregisterTimeout = 2 * time.Second

func main() {
	// ctx is cancelled when the process should terminate (e.g. docker stop).
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()

	// fatal logs msg using the default logger and exits. cancel is called
	// explicitly since os.Exit does not run deferred functions.
	fatal := func(msg string, args ...any) {
		slog.Error(msg, args...)
		cancel()
		os.Exit(1)
	}

	configFilePath := "/etc/cisidm/config.hcl"

	if path := os.Getenv("CONFIG_FILE"); path != "" {
		configFilePath = path
	}

	// get configuration from environment
	cfg, err := config.LoadFile(configFilePath)
	if err != nil {
		fatal("failed to parse config file", "path", configFilePath, "error", err)
	}

	level, err := logging.ParseLevel(cfg.LogLevel)
	if err != nil {
		fatal("failed to parse log level", "error", err)
	}

	// Configure the logger and make sure it's used everywhere: as the slog
	// default and attached to the root context so log.L(ctx) picks it up.
	logger := logging.New(os.Stderr, level)
	slog.SetDefault(logger)
	ctx = log.WithLogger(ctx, logger)

	logger.Info("successfully loaded configuration", "path", configFilePath, "logLevel", level.String())

	// prepare all application providers.
	providers, db, err := setupAppProviders(ctx, *cfg)
	if err != nil {
		fatal("failed to setup application providers", "error", err)
	}

	// bootstrap the application by creating required roles.
	if err := bootstrap.Bootstrap(ctx, providers.Config, providers.Datastore); err != nil {
		fatal("failed to bootstrap", "error", err)
	}

	// Register at service catalog
	catalog, err := consuldiscover.NewFromEnv()
	if err != nil {
		fatal("failed to get service catalog client", "error", err)
	}

	registration, err := lifecycle.Register(ctx, logger, catalog, discovery.ServiceInstance{
		Name:    string(wellknown.IdmV1ServiceScope),
		Address: cfg.Server.AdminListenAddr,
	})
	if err != nil {
		logger.Error("failed to register service at catalog", "error", err)
	}

	// The servers run until serveCtx is cancelled. On shutdown, the instance is
	// removed from the service catalog first so other services stop sending
	// requests to it, then the servers complete in-flight requests.
	serveCtx, stopServing := context.WithCancel(context.WithoutCancel(ctx))
	defer stopServing()

	var shutdownOnce sync.Once
	beginShutdown := func() {
		shutdownOnce.Do(func() {
			if registration != nil {
				deregisterCtx, cancel := context.WithTimeout(context.Background(), deregisterTimeout)
				defer cancel()

				if err := registration.Deregister(deregisterCtx); err != nil {
					logger.Error("failed to deregister from service catalog", "error", err)
				}
			}

			stopServing()
		})
	}

	go func() {
		select {
		case <-ctx.Done():
			logger.Info("received termination signal, shutting down")
			beginShutdown()
		case <-serveCtx.Done():
		}
	}()

	// finally, start of the HTTP/2 servers. Blocks until they are shut down.
	serveErr := startServer(serveCtx, providers)

	// in case the servers stopped on their own
	beginShutdown()

	if err := db.Close(); err != nil {
		logger.Error("failed to close database", "error", err)
	}

	if serveErr != nil {
		fatal("failed to serve", "error", serveErr)
	}

	logger.Info("shutdown complete")
}

// setupAppProviders opens the database and prepares all application providers.
// The returned database must be closed by the caller.
func setupAppProviders(ctx context.Context, cfg config.Config) (*app.Providers, *sql.DB, error) {
	db, err := sql.Open("sqlite3_extended", cfg.DatabaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open database at %q: %q", cfg.DatabaseURL, err)
	}

	// connect to rqlite
	datastore := repo.New(db)

	// Try to create/migrate the users tables.
	if n, err := repo.Migrate(ctx, db); err == nil {
		log.L(ctx).Info("successfully applied migrations", "count", n)
	} else {
		return nil, nil, fmt.Errorf("failed to migrate database: %w", err)
	}

	log.L(ctx).Info("successfully migrated database")

	// Repair passkeys stored without id (see AssignMissingWebauthnCredIDs).
	if n, err := datastore.AssignMissingWebauthnCredIDs(ctx); err != nil {
		return nil, nil, fmt.Errorf("failed to assign missing passkey ids: %w", err)
	} else if n > 0 {
		log.L(ctx).Info("assigned ids to passkeys stored without id", "count", n)
	}

	// Prepare the template engine used for notification templates.
	tmplEngine, err := tmpl.New(datastore)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to prepare template engine: %w", err)
	}

	// Prepare the proto registry used for reflection operations.
	reg, err := getProtoRegistry()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create proto registry: %w", err)
	}

	// Prepare a new validator used to validate incoming requests.
	validator, err := protovalidate.New()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create protovalidate.Validator: %w", err)
	}

	// prepare a new Twilio SMS provider.
	var smsProvider sms.Sender
	if cfg.Twilio != nil {
		smsProvider, err = sms.New(sms.Account{
			From:        cfg.Twilio.From,
			AccountSid:  cfg.Twilio.AccountSid,
			AccessToken: cfg.Twilio.AccessToken,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("failed to setup sms provider: %w", err)
		}
	} else {
		smsProvider = sms.NewNoopProvider()
	}

	// prepare the mailer
	var mailSender mailer.Mailer
	if cfg.MailConfig != nil {
		mailSender, err = mailer.New(mailer.Account{
			Host:          cfg.MailConfig.Host,
			Port:          cfg.MailConfig.Port,
			Username:      cfg.MailConfig.Username,
			Password:      cfg.MailConfig.Password,
			From:          cfg.MailConfig.From,
			AllowInsecure: cfg.MailConfig.AllowInsecure,
			UseSSL:        cfg.MailConfig.UseSSL,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("failed to setup mail provider: %w", err)
		}
	} else {
		mailSender = new(mailer.NoOpMailer)
	}

	cache := cache.NewInMemoryCache()
	commonService := common.New(datastore, cfg, cache)

	// prepare engine options
	options := []policy.EngineOption{}
	for _, p := range cfg.PolicyConfig.Policies {
		options = append(options, policy.WithRawPolicy(p.Name, p.Content))
	}

	if cfg.PolicyConfig.Debug {
		options = append(options, policy.WithDebug())
	}

	// prepare rego policy engine
	engine, err := policy.NewEngine(ctx, cfg.PolicyConfig.Directories, options...)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to prepare policy engine: %w", err)
	}

	providers := &app.Providers{
		TemplateEngine: tmplEngine,
		SMSSender:      smsProvider,
		Mailer:         mailSender,
		Datastore:      datastore,
		Config:         cfg,
		Common:         commonService,
		ProtoRegistry:  reg,
		Validator:      validator,
		Cache:          cache,
		PolicyEngine:   engine,
	}

	return providers, db, nil
}
