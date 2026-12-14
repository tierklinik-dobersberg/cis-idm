package lifecycle

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tierklinik-dobersberg/apis/pkg/discovery"
)

type fakeCatalog struct {
	mu           sync.Mutex
	registered   []discovery.ServiceInstance
	healthy      int
	deregistered []discovery.ServiceInstance
}

func (f *fakeCatalog) Register(_ context.Context, i discovery.ServiceInstance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.registered = append(f.registered, i)
	return nil
}

func (f *fakeCatalog) Deregister(_ context.Context, i discovery.ServiceInstance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deregistered = append(f.deregistered, i)
	return nil
}

func (f *fakeCatalog) MarkHealthy(context.Context, discovery.ServiceInstance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.healthy++
	return nil
}

func (f *fakeCatalog) Discover(context.Context, string) ([]discovery.ServiceInstance, error) {
	return nil, nil
}

func TestRegistration(t *testing.T) {
	catalog := &fakeCatalog{}

	reg, err := Register(context.Background(), discardLogger, catalog, discovery.ServiceInstance{
		Name:    "tkd.idm.v1",
		Address: ":8081",
	})
	require.NoError(t, err)

	hostname, err := os.Hostname()
	require.NoError(t, err)

	expected := discovery.ServiceInstance{
		Name:     "tkd.idm.v1",
		Instance: hostname,
		Address:  hostname + ":8081",
	}

	require.Equal(t, []discovery.ServiceInstance{expected}, catalog.registered)

	// the instance is marked healthy right away
	require.Eventually(t, func() bool {
		catalog.mu.Lock()
		defer catalog.mu.Unlock()
		return catalog.healthy > 0
	}, time.Second, 10*time.Millisecond)

	require.NoError(t, reg.Deregister(context.Background()))
	require.Equal(t, []discovery.ServiceInstance{expected}, catalog.deregistered)

	// health updates stopped
	catalog.mu.Lock()
	healthy := catalog.healthy
	catalog.mu.Unlock()

	time.Sleep(2 * healthInterval / 5)

	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	require.Equal(t, healthy, catalog.healthy)
}

func TestRegistrationRejectsInvalidAddress(t *testing.T) {
	_, err := Register(context.Background(), discardLogger, &fakeCatalog{}, discovery.ServiceInstance{Name: "x", Address: "no-port"})
	require.Error(t, err)
}
