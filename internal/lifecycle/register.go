package lifecycle

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/tierklinik-dobersberg/apis/pkg/discovery"
)

// healthInterval is the interval at which the service instance is marked as
// healthy. Discoverer implementations mark instances as unhealthy if this does
// not happen for 10 seconds.
const healthInterval = 5 * time.Second

// Registration is a service instance registered at a service catalog.
type Registration struct {
	catalog  discovery.Discoverer
	instance discovery.ServiceInstance
	log      *slog.Logger

	stop chan struct{}
	done chan struct{}
}

// Register registers instance at catalog and keeps marking it as healthy
// until Deregister is called.
//
// Unlike discovery.Register from the apis package, deregistration can be
// awaited so the instance is removed from the catalog before the process
// exits.
func Register(ctx context.Context, log *slog.Logger, catalog discovery.Discoverer, instance discovery.ServiceInstance) (*Registration, error) {
	host, port, err := net.SplitHostPort(instance.Address)
	if err != nil {
		return nil, fmt.Errorf("%s: expected address to be <host>:<port>: %w", instance.Name, err)
	}

	hostname, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("failed to get hostname: %w", err)
	}

	if host == "" {
		host = hostname
	}
	instance.Address = net.JoinHostPort(host, port)

	if instance.Instance == "" {
		instance.Instance = hostname
	}

	if err := catalog.Register(ctx, instance); err != nil {
		return nil, fmt.Errorf("failed to register service instance %q: %w", instance.Instance, err)
	}

	reg := &Registration{
		catalog:  catalog,
		instance: instance,
		log:      log.With("instance", instance.Instance, "service", instance.Name),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}

	go reg.markHealthy()

	return reg, nil
}

func (reg *Registration) markHealthy() {
	defer close(reg.done)

	ticker := time.NewTicker(healthInterval)
	defer ticker.Stop()

	for {
		ctx, cancel := context.WithTimeout(context.Background(), healthInterval)
		if err := reg.catalog.MarkHealthy(ctx, reg.instance); err != nil {
			reg.log.Error("failed to mark service instance as healthy", "error", err)
		}
		cancel()

		select {
		case <-reg.stop:
			return
		case <-ticker.C:
		}
	}
}

// Deregister stops marking the instance as healthy and removes it from the
// catalog.
func (reg *Registration) Deregister(ctx context.Context) error {
	close(reg.stop)
	<-reg.done

	if err := reg.catalog.Deregister(ctx, reg.instance); err != nil {
		return fmt.Errorf("failed to deregister service instance %q: %w", reg.instance.Instance, err)
	}

	reg.log.Info("deregistered from service catalog")

	return nil
}
