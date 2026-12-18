package server

import (
	"context"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/cybozu-go/cke"
)

// Integrator defines interface to integrate external addon into CKE server.
type Integrator interface {
	// StartWatch starts watching etcd until the context is canceled.
	//
	// It should send an empty struct to the channel when some event occurs.
	// To avoid blocking, use select when sending.
	//
	// If the integrator does not implement StartWatch, simply return nil.
	StartWatch(context.Context, chan<- struct{}) error

	// Init is called just once when the server becomes a new leader.
	Init(ctx context.Context, leaderKey string) error

	// Do does something for CKE.  leaderKey is an etcd object key that
	// exists as long as the current process is the leader.
	Do(ctx context.Context, leaderKey string, clusterStatus *cke.ClusterStatus) error
}

// RunIntegrator simply executes Integrator until ctx is canceled.
// This is for debugging.
func RunIntegrator(ctx context.Context, it Integrator) error {
	ch := make(chan struct{}, 1)
	g, ctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		return it.StartWatch(ctx, ch)
	})
	g.Go(func() error {
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ch:
			case <-time.After(5 * time.Second):
			}

			err := it.Do(ctx, cke.KeySabakanTemplate, nil)
			if err != nil {
				return err
			}
		}
	})

	return g.Wait()
}
