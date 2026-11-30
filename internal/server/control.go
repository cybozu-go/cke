package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cybozu-go/log"
	"github.com/cybozu-go/well"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/client/v3/concurrency"
	"k8s.io/apimachinery/pkg/util/rand"

	"github.com/cybozu-go/cke"
	"github.com/cybozu-go/cke/internal/metrics"
)

var errCommandFailure = errors.New("command failed")

// fnReconcileID is the log field name of the reconcile ID.
const fnReconcileID = "reconcile_id"

type reconcileIDKey struct{}

// withReconcileID returns a context that has a new random reconcile ID.
func withReconcileID(ctx context.Context) context.Context {
	return context.WithValue(ctx, reconcileIDKey{}, rand.String(8))
}

// logFields adds the reconcile ID in ctx to fields.
func logFields(ctx context.Context, fields map[string]any) map[string]any {
	id, ok := ctx.Value(reconcileIDKey{}).(string)
	if !ok {
		return fields
	}
	if fields == nil {
		fields = make(map[string]any)
	}
	fields[fnReconcileID] = id
	return fields
}

// Controller manage operations
type Controller struct {
	session *concurrency.Session
	addon   Integrator
	config  *Config
}

// NewController construct controller instance
func NewController(s *concurrency.Session, addon Integrator, config *Config) Controller {
	return Controller{s, addon, config}
}

// Run execute procedures with leader elections
func (c Controller) Run(ctx context.Context) error {
	metrics.UpdateLeader(false)

	hostname, err := os.Hostname()
	if err != nil {
		return err
	}

	e := concurrency.NewElection(c.session, cke.KeyLeader)

	// When the etcd is stopping, the Campaign will hang up.
	// So check the session and exit if the session is closed.
	doneCh := make(chan error)
	go func() {
		doneCh <- e.Campaign(ctx, hostname)
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.session.Done():
		return errors.New("failed to campaign: session is closed")
	case err := <-doneCh:
		if err != nil {
			return fmt.Errorf("failed to campaign: %s", err.Error())
		}
	}

	leaderKey := e.Key()
	log.Info("I am the leader", map[string]any{
		"session": c.session.Lease(),
	})
	metrics.UpdateLeader(true)

	// Release the leader before terminating.
	defer func() {
		select {
		case <-c.session.Done():
			log.Warn("session is closed, skip resign", nil)
			return
		default:
			ctxWithTimeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := e.Resign(ctxWithTimeout)
			if err != nil {
				log.Error("failed to resign", map[string]any{
					log.FnError: err,
				})
			}
		}
	}()

	if c.addon != nil {
		if err := c.addon.Init(ctx, leaderKey); err != nil {
			return fmt.Errorf("failed to init the addon: %w", err)
		}
	}

	return c.runLoop(ctx, leaderKey)
}

func (c Controller) runLoop(ctx context.Context, leaderKey string) error {
	err := c.checkLastOp(ctx, leaderKey)
	if err != nil {
		return err
	}

	watchChan := make(chan struct{})
	var addonChan chan struct{}

	env := well.NewEnvironment(ctx)
	if c.addon != nil {
		addonChan = make(chan struct{}, 1)
		env.Go(func(ctx context.Context) error {
			return c.addon.StartWatch(ctx, addonChan)
		})
	}

	// Watch my leadership.
	env.Go(func(ctx context.Context) error {
		ch := c.session.Client().Watch(ctx, leaderKey, clientv3.WithFilterPut())
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-c.session.Done():
				return errors.New("session is closed")
			case resp, ok := <-ch:
				if !ok {
					return errors.New("watch is closed")
				}
				if resp.Err() != nil {
					return resp.Err()
				}
				for _, ev := range resp.Events {
					if ev.Type == clientv3.EventTypeDelete {
						return errors.New("leader key is deleted")
					}
				}
			}
		}
	})

	env.Go(func(ctx context.Context) error {
		return startWatcher(ctx, c.session.Client(), watchChan)
	})

	env.Go(func(ctx context.Context) error {
		select {
		case <-watchChan:
		case <-ctx.Done():
			return ctx.Err()
		}
		ticker := time.NewTicker(c.config.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			default:
			}
			err := c.runOnce(ctx, leaderKey, ticker.C, watchChan, addonChan)
			if err != nil {
				return err
			}
		}
	})

	env.Go(func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		ticker := time.NewTicker(c.config.CertsGCInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
			}
			err := c.runTidyExpiredCertificates(ctx)
			if err != nil {
				return err
			}
		}
	})

	env.Stop()
	return env.Wait()
}

func (c Controller) checkLastOp(ctx context.Context, leaderKey string) error {
	storage := cke.Storage{
		Client: c.session.Client(),
	}
	records, err := storage.GetRecords(ctx, 1)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}

	r := records[0]
	if r.Status == cke.StatusCancelled || r.Status == cke.StatusCompleted {
		return nil
	}

	log.Warn("cancel the orphaned operation", map[string]any{
		"id": r.ID,
		"op": r.Operation,
	})
	r.Cancel()
	return storage.UpdateRecord(ctx, leaderKey, r)
}

func (c Controller) runOnce(ctx context.Context, leaderKey string, tick <-chan time.Time, watchChan, addonChan <-chan struct{}) (err error) {
	ctx = withReconcileID(ctx)
	log.Info("start reconcile", logFields(ctx, nil))
	startTime := time.Now()

	wait := false
	defer func() {
		fields := logFields(ctx, map[string]any{
			"elapsed": time.Since(startTime).Seconds(),
		})
		if err != nil {
			fields[log.FnError] = err
		}
		log.Info("finish reconcile", fields)

		if !wait {
			return
		}
		select {
		case <-watchChan:
		case <-addonChan:
		case <-ctx.Done():
		case <-tick:
		}
	}()

	storage := cke.Storage{
		Client: c.session.Client(),
	}

	ts := time.Now().UTC()
	cluster, err := storage.GetCluster(ctx)
	switch err {
	case cke.ErrNotFound:
		wait = true
		if c.addon != nil {
			return c.addon.Do(ctx, leaderKey, nil)
		}
		return nil
	case nil:
	default:
		return err
	}

	err = cluster.Validate(false)
	if err != nil {
		log.Error("invalid cluster configuration", logFields(ctx, map[string]any{
			log.FnError: err,
		}))
		wait = true
		// lint:ignore nilerr  Try again.
		return nil
	}

	inf, err := cke.NewInfrastructure(ctx, cluster, storage)
	if err != nil {
		// When the vault token is revoked, the following error will be returned. In this case, CKE can not continue any operations.
		// Error: "Error making API request.\n\nURL: GET <<URL>>\nCode: 403. Errors:\n\n* permission denied"
		if strings.Contains(err.Error(), "403") {
			log.Error("vault token was revoked", logFields(ctx, map[string]any{
				log.FnError: err,
			}))
			return err
		}

		wait = true
		log.Error("failed to initialize infrastructure", logFields(ctx, map[string]any{
			log.FnError: err,
		}))
		// lint:ignore nilerr  Try again.
		return nil
	}
	defer inf.Close()

	// prepare service account signing
	_, err = storage.GetServiceAccountCert(ctx)
	switch err {
	case nil:
	case cke.ErrNotFound:
		crt, key, err := cke.KubernetesCA{}.IssueForServiceAccount(ctx, inf)
		if err != nil {
			return err
		}
		err = storage.PutServiceAccountData(ctx, leaderKey, crt, key)
		if err != nil {
			return err
		}
	default:
		return err
	}

	status, err := c.GetClusterStatus(ctx, cluster, inf)
	if err != nil {
		wait = true
		log.Warn("failed to get cluster status", logFields(ctx, map[string]any{
			log.FnError: err,
		}))
		// lint:ignore nilerr  Try again.
		return nil
	}

	constraints, err := inf.Storage().GetConstraints(ctx)
	if err != nil {
		return err
	}

	rcs, err := inf.Storage().GetAllResources(ctx)
	if err != nil {
		return err
	}

	currentRunningState, err := inf.Storage().IsRebootQueueRunning(ctx)
	if err != nil {
		return err
	}
	nextRunningState := status.RebootQueue.Enabled && len(status.RebootQueue.Entries) > 0
	if currentRunningState != nextRunningState {
		err := inf.Storage().SetRebootQueueRunning(ctx, nextRunningState)
		if err != nil {
			return err
		}
	}

	ops, phase := DecideOps(cluster, status, constraints, rcs, c.config)

	st := &cke.ServerStatus{
		Phase:     phase,
		Timestamp: ts,
	}
	err = storage.SetStatus(ctx, c.session.Lease(), st)
	if err != nil {
		return err
	}
	metrics.UpdateOperationPhase(phase, ts)

	if len(ops) == 0 {
		wait = true
		if c.addon != nil {
			return c.addon.Do(ctx, leaderKey, status)
		}
		return nil
	}

	// Reflect sabakan machine status when CKE does not need to do
	// anything except for rebooting nodes.
	if c.addon != nil && phase == cke.PhaseRebootNodes {
		if err := c.addon.Do(ctx, leaderKey, status); err != nil {
			return err
		}
	}

	for _, op := range ops {
		err := runOp(ctx, op, leaderKey, storage, inf)
		switch err {
		case nil:
		case errCommandFailure:
			wait = true
			return nil
		default:
			return err
		}
	}

	return nil
}

func runOp(ctx context.Context, op cke.Operator, leaderKey string, storage cke.Storage, inf cke.Infrastructure) error {
	// register operation record
	id, err := storage.NextRecordID(ctx)
	if err != nil {
		return err
	}
	record := cke.NewRecord(id, op.Name(), op.Targets())
	err = storage.RegisterRecord(ctx, leaderKey, record)
	if err != nil {
		return err
	}
	log.Info("begin new operation", logFields(ctx, map[string]any{
		"op": op.Name(),
	}))

	for {
		commander := op.NextCommand()
		if commander == nil {
			break
		}

		// check the context before proceed
		select {
		case <-ctx.Done():
			record.Cancel()
			err = storage.UpdateRecord(ctx, leaderKey, record)
			if err != nil {
				return err
			}
			log.Info("interrupt the operation due to cancellation", logFields(ctx, map[string]any{
				"op": op.Name(),
			}))
			return nil
		default:
		}

		log.Info("record targets", logFields(ctx, map[string]any{
			"op":      op.Name(),
			"targets": strings.Join(op.Targets(), " "),
		}))

		record.SetCommand(commander.Command())
		err = storage.UpdateRecord(ctx, leaderKey, record)
		if err != nil {
			return err
		}
		log.Info("execute a command", logFields(ctx, map[string]any{
			"op":      op.Name(),
			"command": commander.Command().String(),
		}))
		err = commander.Run(ctx, inf, leaderKey)
		if err == nil {
			continue
		}
		log.Error("command failed", logFields(ctx, map[string]any{
			log.FnError: err,
			"op":        op.Name(),
			"command":   commander.Command().String(),
		}))
		record.SetError(err)
		err2 := storage.UpdateRecord(ctx, leaderKey, record)
		if err2 != nil {
			return err2
		}

		// return errCommandFailure instead of err as command failure need to be
		// handled gracefully.
		return errCommandFailure
	}

	if iop, ok := op.(cke.InfoOperator); ok {
		record.SetInfo(iop.Info())
	}

	record.Complete()
	err = storage.UpdateRecord(ctx, leaderKey, record)
	if err != nil {
		return err
	}
	log.Info("operation completed", logFields(ctx, map[string]any{
		"op": op.Name(),
	}))
	return nil
}

func (c Controller) runTidyExpiredCertificates(ctx context.Context) error {
	storage := cke.Storage{
		Client: c.session.Client(),
	}

	cfg, err := storage.GetVaultConfig(ctx)
	if err != nil {
		log.Warn("failed to get vault config. skip tidy", map[string]any{
			log.FnError: err,
		})
		// lint:ignore nilerr  Tidy is not mandatory.
		return nil
	}

	client, _, err := cke.VaultClient(cfg)
	if err != nil {
		return err
	}

	for _, ca := range cke.CAKeys {
		if err := c.TidyExpiredCertificates(ctx, client, cke.VaultPKIKey(ca)); err != nil {
			log.Warn("failed to tidy expired certificates", map[string]any{
				log.FnError: err,
				"ca":        ca,
			})
		}
	}

	return nil
}
