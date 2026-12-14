// Package lifecycle runs the HTTP servers and the service registration of
// cisidm and shuts them down gracefully.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	servertiming "github.com/mitchellh/go-server-timing"
	"github.com/tierklinik-dobersberg/apis/pkg/server"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

// Server is an HTTP server supporting HTTP/1.1 and cleartext HTTP/2 (h2c)
// that can be shut down gracefully, including in-flight h2c requests.
type Server struct {
	*http.Server

	inflight atomic.Int64

	listening  chan struct{}
	listenAddr string
}

// NewServer creates a server like server.CreateWithOptions from the apis
// package but with support for graceful shutdown of h2c connections:
//
//   - The HTTP/2 server used for h2c is configured with the http.Server so
//     Shutdown sends a GOAWAY frame to all HTTP/2 connections. Otherwise
//     clients keep sending new requests on existing connections.
//   - h2c connections are hijacked and thus not tracked by http.Server. The
//     h2c handler blocks for the lifetime of such a connection, so counting
//     at that level allows to wait until all HTTP/2 connections are closed,
//     i.e. all their responses have been written. For HTTP/1.1, it counts
//     the in-flight requests.
func NewServer(addr string, handler http.Handler, opts ...server.CreateOption) (*Server, error) {
	srv := &Server{listening: make(chan struct{})}

	srv.Server = &http.Server{
		Addr:    addr,
		Handler: servertiming.Middleware(handler, nil),
	}

	for _, opt := range opts {
		if err := opt(srv.Server); err != nil {
			return nil, fmt.Errorf("create option: %w", err)
		}
	}

	h2s := &http2.Server{}
	if err := http2.ConfigureServer(srv.Server, h2s); err != nil {
		return nil, fmt.Errorf("failed to configure HTTP/2: %w", err)
	}

	srv.Handler = srv.track(h2c.NewHandler(srv.Handler, h2s))

	return srv, nil
}

func (srv *Server) track(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.inflight.Add(1)
		defer srv.inflight.Add(-1)

		next.ServeHTTP(w, r)
	})
}

// Listening is closed once the server is listening.
func (srv *Server) Listening() <-chan struct{} {
	return srv.listening
}

// ListenAddr returns the address the server is listening on. It's only valid
// after Listening is closed and differs from Addr if the port is 0.
func (srv *Server) ListenAddr() string {
	return srv.listenAddr
}

// InFlight returns the number of HTTP/1.1 requests being handled plus the
// number of open HTTP/2 connections.
func (srv *Server) InFlight() int64 {
	return srv.inflight.Load()
}

// shutdown stops accepting new connections and requests and waits until all
// in-flight requests are done or ctx is done. In the latter case all
// remaining connections are closed.
func (srv *Server) shutdown(ctx context.Context, log *slog.Logger) error {
	// Closes the listeners and idle connections, sends GOAWAY to HTTP/2
	// connections and waits for active HTTP/1.1 connections.
	err := srv.Server.Shutdown(ctx)

	// Wait for in-flight requests and h2c connections which Shutdown does not
	// know about. After the GOAWAY, HTTP/2 connections are closed by the
	// server once all their streams are done.
	if err == nil {
		err = waitUntil(ctx, func() bool { return srv.InFlight() == 0 })
	}

	if err != nil {
		log.Warn("graceful shutdown timed out, closing remaining connections", "addr", srv.Addr, "inflight", srv.InFlight())

		if closeErr := srv.Server.Close(); closeErr != nil {
			return errors.Join(err, closeErr)
		}

		return err
	}

	return nil
}

func waitUntil(ctx context.Context, cond func() bool) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for !cond() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}

	return nil
}

// Serve runs all servers until ctx is cancelled or one of them fails to
// serve. Afterwards all servers are shut down gracefully: in-flight requests
// get up to shutdownTimeout to complete before remaining connections are
// closed.
//
// Serve returns after all servers have been shut down. It returns an error if
// a server failed to serve (e.g. the address is already in use).
func Serve(ctx context.Context, log *slog.Logger, shutdownTimeout time.Duration, servers ...*Server) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		serveWg  sync.WaitGroup
		serveErr = make(chan error, len(servers))
	)

	for _, srv := range servers {
		// Listen first so an error (e.g. address in use) is reported
		// before reporting the server as running.
		l, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			serveErr <- fmt.Errorf("%s: %w", srv.Addr, err)
			cancel()

			break
		}

		srv.listenAddr = l.Addr().String()
		close(srv.listening)

		serveWg.Add(1)
		go func() {
			defer serveWg.Done()

			if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
				serveErr <- fmt.Errorf("%s: %w", srv.Addr, err)
				cancel()
			}
		}()

		log.Info("server started", "addr", srv.Addr)
	}

	<-ctx.Done()

	log.Info("shutting down servers", "timeout", shutdownTimeout)

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()

	var shutdownWg sync.WaitGroup
	for _, srv := range servers {
		shutdownWg.Add(1)
		go func() {
			defer shutdownWg.Done()

			if err := srv.shutdown(shutdownCtx, log); err != nil {
				log.Error("failed to shut down server gracefully", "addr", srv.Addr, "error", err)
			}
		}()
	}

	shutdownWg.Wait()
	serveWg.Wait()

	close(serveErr)

	var errs []error
	for err := range serveErr {
		errs = append(errs, err)
	}

	return errors.Join(errs...)
}
