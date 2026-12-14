package lifecycle

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/http2"
)

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func http1Client() *http.Client {
	return &http.Client{Transport: &http.Transport{}}
}

// h2cClient talks cleartext HTTP/2 with prior knowledge, like the connect
// clients of other services do.
func h2cClient() *http.Client {
	return &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
}

type result struct {
	body  string
	proto int
	err   error
}

func get(client *http.Client, url string) result {
	res, err := client.Get(url)
	if err != nil {
		return result{err: err}
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	return result{body: string(body), proto: res.ProtoMajor, err: err}
}

// startServe starts Serve in the background and returns a function to wait for
// it to return.
func startServe(t *testing.T, ctx context.Context, timeout time.Duration, servers ...*Server) func() (error, time.Duration) {
	t.Helper()

	done := make(chan error, 1)
	go func() { done <- Serve(ctx, discardLogger, timeout, servers...) }()

	for _, srv := range servers {
		select {
		case <-srv.Listening():
		case <-time.After(5 * time.Second):
			t.Fatal("server did not start listening")
		}
	}

	return func() (error, time.Duration) {
		start := time.Now()
		select {
		case err := <-done:
			return err, time.Since(start)
		case <-time.After(10 * time.Second):
			t.Fatal("Serve did not return")
			return nil, 0
		}
	}
}

func TestShutdownWaitsForInFlightRequests(t *testing.T) {
	clients := map[string]struct {
		client *http.Client
		proto  int
	}{
		"HTTP/1.1": {http1Client(), 1},
		"h2c":      {h2cClient(), 2},
	}

	for name, tc := range clients {
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{})
			srv, err := NewServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				time.Sleep(500 * time.Millisecond)
				_, _ = w.Write([]byte("done"))
			}))
			require.NoError(t, err)

			ctx, cancel := context.WithCancel(context.Background())
			wait := startServe(t, ctx, 5*time.Second, srv)

			res := make(chan result, 1)
			go func() { res <- get(tc.client, "http://"+srv.ListenAddr()) }()

			<-started
			cancel() // e.g. SIGTERM

			err, _ = wait()
			require.NoError(t, err)

			// Serve only returned after the in-flight request completed
			select {
			case r := <-res:
				require.NoError(t, r.err)
				require.Equal(t, "done", r.body)
				require.Equal(t, tc.proto, r.proto)
			default:
				t.Fatal("Serve returned before the in-flight request completed")
			}

			// new connections are refused
			_, err = net.DialTimeout("tcp", srv.ListenAddr(), time.Second)
			require.Error(t, err)
		})
	}
}

func TestShutdownSendsGoAwayToH2CConnections(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 10)

	srv, err := NewServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		if r.URL.Path == "/slow" {
			<-release
		}
		_, _ = w.Write([]byte("ok"))
	}))
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	wait := startServe(t, ctx, 5*time.Second, srv)

	client := h2cClient()
	base := "http://" + srv.ListenAddr()

	// keep the connection busy so the server waits for it
	slow := make(chan result, 1)
	go func() { slow <- get(client, base+"/slow") }()
	<-started

	cancel()

	// After GOAWAY the client must not send new requests on the existing
	// connection (and dialing a new one fails since the listener is closed).
	require.Eventually(t, func() bool {
		return get(client, base+"/fast").err != nil
	}, 5*time.Second, 50*time.Millisecond)

	close(release)
	require.NoError(t, (<-slow).err)

	err, _ = wait()
	require.NoError(t, err)
}

func TestShutdownTimeoutClosesConnections(t *testing.T) {
	block := make(chan struct{})
	defer close(block)

	started := make(chan struct{})
	srv, err := NewServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	wait := startServe(t, ctx, 300*time.Millisecond, srv)

	res := make(chan result, 1)
	go func() { res <- get(http1Client(), "http://"+srv.ListenAddr()) }()
	<-started

	cancel()

	err, took := wait()
	require.NoError(t, err)
	require.Less(t, took, 2*time.Second, "Serve must not wait longer than the shutdown timeout")

	// the hanging request has been aborted
	select {
	case r := <-res:
		require.Error(t, r.err)
	case <-time.After(2 * time.Second):
		t.Fatal("the hanging request was not aborted")
	}
}

func TestServeReportsListenErrors(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	first, err := NewServer("127.0.0.1:0", http.NotFoundHandler())
	require.NoError(t, err)

	// the address is already in use
	second, err := NewServer(l.Addr().String(), http.NotFoundHandler())
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), discardLogger, time.Second, first, second) }()

	select {
	case err := <-done:
		require.ErrorContains(t, err, l.Addr().String())
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}
}
