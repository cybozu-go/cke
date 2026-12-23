package server

import (
	"context"
	"fmt"
	"sync"

	"github.com/cybozu-go/log"
	"github.com/cybozu-go/well"

	"github.com/cybozu-go/cke"
	"github.com/cybozu-go/cke/internal/op"
)

// GetClusterStatus consults the whole cluster and constructs *ClusterStatus.
func (c Controller) GetClusterStatus(ctx context.Context, cluster *cke.Cluster, inf cke.Infrastructure) (*cke.ClusterStatus, error) {
	var mu sync.Mutex
	statuses := make(map[string]*cke.NodeStatus)

	env := well.NewEnvironment(ctx)
	for _, n := range cluster.Nodes {
		n := n
		env.Go(func(ctx context.Context) error {
			ns, err := op.GetNodeStatus(ctx, inf, n, cluster)
			if err != nil {
				return fmt.Errorf("%s: %v", n.Address, err)
			}

			mu.Lock()
			statuses[n.Address] = ns
			mu.Unlock()
			return nil
		})
	}
	env.Stop()
	err := env.Wait()
	if err != nil {
		return nil, err
	}

	cs := new(cke.ClusterStatus)
	version, err := inf.Storage().GetConfigVersion(ctx)
	if err != nil {
		return nil, err
	}
	cs.ConfigVersion = version
	cs.NodeStatuses = statuses

	var etcdRunning bool
	for _, n := range cke.ControlPlanes(cluster.Nodes) {
		ns := statuses[n.Address]
		if ns.Etcd.IsAddedMember {
			etcdRunning = true
			break
		}
	}
	if !etcdRunning {
		return cs, nil
	}

	ecs, err := op.GetEtcdClusterStatus(ctx, inf, cluster.Nodes)
	if err != nil {
		log.Warn("failed to get etcd cluster status", logFields(ctx, map[string]any{
			log.FnError: err,
		}))
		// lint:ignore nilerr  Proceed with as much cluster statuses as we can gather.
		return cs, nil
	}
	cs.Etcd = ecs

	cs.Etcd.AutoDefragDisabled, err = inf.Storage().IsAutoDefragDisabled(ctx)
	if err != nil {
		return nil, err
	}

	var livingMaster *cke.Node
	for _, n := range cke.ControlPlanes(cluster.Nodes) {
		ns := statuses[n.Address]
		if ns.APIServer.Running {
			livingMaster = n
			break
		}
	}
	if livingMaster == nil {
		return cs, nil
	}

	kcs, err := op.GetKubernetesClusterStatus(ctx, inf, livingMaster, cluster)
	if err != nil {
		log.Error("failed to get kubernetes cluster status", logFields(ctx, map[string]any{
			log.FnError: err,
		}))
		return nil, err
	}
	cs.Kubernetes = kcs

	repairQueueStatus, err := op.GetRepairQueueStatus(ctx, inf, livingMaster, cluster)
	if err != nil {
		return nil, err
	}
	cs.RepairQueue = repairQueueStatus

	apiServers := map[string]bool{}
	for _, n := range cke.ControlPlanes(cluster.Nodes) {
		apiServers[n.Address] = true
	}

	rebootQueueStatus, err := op.GetRebootQueueStatus(ctx, inf, livingMaster, cluster, apiServers)
	if err != nil {
		return nil, err
	}
	cs.RebootQueue = rebootQueueStatus

	return cs, nil
}
