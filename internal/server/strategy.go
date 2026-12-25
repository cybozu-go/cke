package server

import (
	"slices"
	"time"

	"github.com/cybozu-go/log"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/cybozu-go/cke"
	"github.com/cybozu-go/cke/internal/images"
	"github.com/cybozu-go/cke/internal/op"
	"github.com/cybozu-go/cke/internal/op/clusterdns"
	"github.com/cybozu-go/cke/internal/op/etcd"
	"github.com/cybozu-go/cke/internal/op/k8s"
	"github.com/cybozu-go/cke/internal/op/nodedns"
	"github.com/cybozu-go/cke/internal/static"
)

// DecideOps returns the next operations to do and the operation phase.
// This returns nil when no operations need to be done.
func DecideOps(c *cke.Cluster, cs *cke.ClusterStatus, constraints *cke.Constraints, resources []cke.ResourceDefinition, config *Config) ([]cke.Operator, cke.OperationPhase) {
	nf := NewNodeFilter(c, cs)

	// 0. Execute upgrade operation if necessary
	if cs.ConfigVersion != cke.ConfigVersion {
		// Upgrade operations run only when all CPs are SSH reachable
		if len(nf.SSHNotConnected(nf.ControlPlaneNodes())) > 0 {
			log.Warn("cannot upgrade for unreachable nodes", nil)
			return nil, cke.PhaseUpgradeAborted
		}
		return []cke.Operator{op.UpgradeOp(cs.ConfigVersion, nf.ControlPlaneNodes())}, cke.PhaseUpgrade
	}

	// 1. Run or restart rivers.  This guarantees:
	// - CKE tools image is pulled on all nodes.
	// - Rivers runs on all nodes and will proxy requests only to control plane nodes.
	if ops := riversOps(c, nf, config.MaxConcurrentUpdates); len(ops) > 0 {
		return ops, cke.PhaseRivers
	}

	// 2. Bootstrap etcd cluster, if not yet.
	if !nf.EtcdBootstrapped() {
		// Etcd boot operations run only when all CPs are SSH reachable
		if len(nf.SSHNotConnected(nf.ControlPlaneNodes())) > 0 {
			log.Warn("cannot bootstrap etcd for unreachable nodes", nil)
			return nil, cke.PhaseEtcdBootAborted
		}
		return []cke.Operator{etcd.BootOp(nf.ControlPlaneNodes(), c.Options.Etcd)}, cke.PhaseEtcdBoot
	}

	// 3. Start etcd containers.
	if nodes := nf.SSHConnected(nf.EtcdStopped(nf.ControlPlaneNodes())); len(nodes) > 0 {
		return []cke.Operator{etcd.StartOp(nodes, c.Options.Etcd)}, cke.PhaseEtcdStart
	}

	// 4. Wait for etcd cluster to become ready
	if !cs.Etcd.IsHealthy {
		return []cke.Operator{etcd.WaitClusterOp(nf.ControlPlaneNodes())}, cke.PhaseEtcdWait
	}

	// 5. Run or restart kubernetes components.
	if ops := k8sOps(c, nf, cs, config.MaxConcurrentUpdates); len(ops) > 0 {
		return ops, cke.PhaseK8sStart
	}

	// 6. Maintain etcd cluster, only when all CPs are SSH reachable.
	if len(nf.SSHNotConnected(nf.ControlPlaneNodes())) == 0 {
		if o := etcdMaintOp(c, nf); o != nil {
			return []cke.Operator{o}, cke.PhaseEtcdMaintain
		}
	}

	// 7. Maintain k8s resources.
	if ops := k8sMaintOps(c, cs, resources, nf); len(ops) > 0 {
		return ops, cke.PhaseK8sMaintain
	}

	// 8. Stop and delete control plane services running on non control plane nodes.
	if ops := cleanOps(c, nf); len(ops) > 0 {
		return ops, cke.PhaseStopCP
	}

	// 9. Uncordon nodes if nodes are cordoned by CKE.
	if o := rebootUncordonOp(cs, nf); o != nil {
		return []cke.Operator{o}, cke.PhaseUncordonNodes
	}

	// 10. Repair machines if repair requests have been arrived to the repair queue, and the number of unreachable nodes is less than a threshold.
	if ops, phaseRepair := repairOps(c, cs, constraints, nf); phaseRepair {
		if !nf.EtcdIsGoodForRepair(constraints.ControlPlaneCount) {
			log.Warn("cannot repair machines because etcd cluster is not responding, is out of sync without a control plane failure, or the control plane is degraded by more than one node", nil)
			return nil, cke.PhaseRepairMachines
		}
		return ops, cke.PhaseRepairMachines
	}

	// 11. Reboot nodes if reboot request has been arrived to the reboot queue, and the number of unreachable nodes is less than a threshold.
	if ops := rebootOps(c, cs, constraints, nf); len(ops) > 0 {
		if !nf.EtcdIsGood() {
			log.Warn("cannot reboot nodes because etcd cluster is not responding and in-sync", nil)
			return nil, cke.PhaseRebootNodes
		}
		return ops, cke.PhaseRebootNodes
	}

	// 12. Defragment etcd.  This comes last and has its own phase not to block
	// the other operations and the integrator when defragmentation keeps
	// failing; it is not essential for the cluster.
	if o := etcdDefragOp(cs, nf); o != nil {
		return []cke.Operator{o}, cke.PhaseEtcdDefrag
	}

	return nil, cke.PhaseCompleted
}

func riversOps(c *cke.Cluster, nf *NodeFilter, maxConcurrentUpdates int) (ops []cke.Operator) {
	if nodes := nf.SSHConnected(nf.RiversStopped(nf.AllNodes())); len(nodes) > 0 {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, op.RiversBootOp(nodes[:max], nf.ControlPlaneNodes(), c.Options.Rivers, op.RiversContainerName, cke.APIServerPort, cke.RiversListenPort))
	}
	if nodes := nf.SSHConnected(nf.RiversOutdated(nf.AllNodes())); len(nodes) > 0 {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, op.RiversRestartOp(nodes[:max], nf.ControlPlaneNodes(), c.Options.Rivers, op.RiversContainerName, cke.APIServerPort, cke.RiversListenPort))
	}
	if nodes := nf.SSHConnected(nf.EtcdRiversStopped(nf.ControlPlaneNodes())); len(nodes) > 0 {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, op.RiversBootOp(nodes[:max], nf.ControlPlaneNodes(), c.Options.EtcdRivers, op.EtcdRiversContainerName, cke.EtcdClientPort, cke.EtcdRiversListenPort))
	}
	if nodes := nf.SSHConnected(nf.EtcdRiversOutdated(nf.ControlPlaneNodes())); len(nodes) > 0 {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, op.RiversRestartOp(nodes[:max], nf.ControlPlaneNodes(), c.Options.EtcdRivers, op.EtcdRiversContainerName, cke.EtcdClientPort, cke.EtcdRiversListenPort))
	}
	return ops
}

func apiserverOps(c *cke.Cluster, nf *NodeFilter, cs *cke.ClusterStatus) (ops []cke.Operator, skipOtherOps bool) {
	// First, do the following operations together to SSH-reachable nodes.
	// - Starting stopped kube-apiservers. (for bootstrapping the Kubernetes cluster or for rebooting controle plane nodes)
	// - Updating outdated and unhealhy apiservers. (for repairing configuration errors)
	var nodes []*cke.Node
	nodes = append(nodes, nf.SSHConnected(nf.APIServerStopped(nf.ControlPlaneNodes()))...)
	nodes = append(nodes, nf.SSHConnected(nf.APIServerOutdated(nf.APIServerUnhealthy(nf.ControlPlaneNodes())))...)
	if len(nodes) > 0 {
		// Set the unhealthy kube-apiservers to NotReady.
		// NOTE: This step should be skipped during bootstraping.
		if nf.HealthyAPIServer() != nil {
			ops = append(ops, masterEndpointOps(c, cs, nf, nil)...)
		}
		kubeletConfig := k8s.GenerateKubeletConfiguration(c.Options.Kubelet, "0.0.0.0", nil)
		ops = append(ops, k8s.APIServerRestartOp(nodes, c.ServiceSubnet, c.Options.APIServer, kubeletConfig.ClusterDomain))
	}
	if len(ops) > 0 {
		return ops, true
	}

	// 1. When SSH-unreachable control plane nodes exist, skip updating k8s components and prioritize recovery via the repair queue or the reboot queue, etc.
	// 2. When unhealthy kube-apiservers exist, wait until they become healthy. Because...
	//     - Updating kube-apiservers should be performed only when all kube-apiservers are healthy.
	//     - Other k8s components should be maintained only when all kube-apiservers are *updated* and healthy, to ensure the upgrade order.
	//       See the version skew policy: https://kubernetes.io/releases/version-skew-policy/
	if len(nf.SSHNotConnected(nf.ControlPlaneNodes())) > 0 || len(nf.APIServerUnhealthy(nf.ControlPlaneNodes())) > 0 {
		// Set the unhealthy kube-apiservers to NotReady.
		if nf.HealthyAPIServer() != nil {
			ops = append(ops, masterEndpointOps(c, cs, nf, nil)...)
		}
		return ops, true
	}

	// Updating kube-apiservers one by one.
	if nodes := nf.SSHConnected(nf.APIServerOutdated(nf.ControlPlaneNodes())); len(nodes) > 0 {
		target := nodes[0] // just one
		ops = append(ops, masterEndpointOps(c, cs, nf, []string{target.Address})...)
		kubeletConfig := k8s.GenerateKubeletConfiguration(c.Options.Kubelet, "0.0.0.0", nil)
		ops = append(ops, k8s.APIServerRestartOp([]*cke.Node{target}, c.ServiceSubnet, c.Options.APIServer, kubeletConfig.ClusterDomain))
		return ops, true
	}

	// Set kube-apiservers to Ready.
	// If a control plane node is about to reboot, set it to NotReady.
	ops = append(ops, masterEndpointOps(c, cs, nf, rebootNextCandidates(cs))...)
	return ops, false
}

func k8sOps(c *cke.Cluster, nf *NodeFilter, cs *cke.ClusterStatus, maxConcurrentUpdates int) (ops []cke.Operator) {
	apiserverOps, skipOtherOps := apiserverOps(c, nf, cs)
	if skipOtherOps {
		return apiserverOps
	}
	ops = append(ops, apiserverOps...)

	// Other CP components
	if nodes := nf.SSHConnected(nf.ControllerManagerStopped(nf.ControlPlaneNodes())); len(nodes) > 0 {
		ops = append(ops, k8s.ControllerManagerBootOp(nodes, c.Name, c.ServiceSubnet, c.Options.ControllerManager))
	}
	if nodes := nf.SSHConnected(nf.ControllerManagerOutdated(nf.ControlPlaneNodes())); len(nodes) > 0 {
		ops = append(ops, k8s.ControllerManagerRestartOp(nodes, c.Name, c.ServiceSubnet, c.Options.ControllerManager))
	}
	if nodes := nf.SSHConnected(nf.SchedulerStopped(nf.ControlPlaneNodes())); len(nodes) > 0 {
		ops = append(ops, k8s.SchedulerBootOp(nodes, c.Name, c.Options.Scheduler))
	}
	if nodes := nf.SSHConnected(nf.SchedulerOutdated(nf.ControlPlaneNodes(), c.Options.Scheduler)); len(nodes) > 0 {
		ops = append(ops, k8s.SchedulerRestartOp(nodes, c.Name, c.Options.Scheduler))
	}

	// For all nodes
	apiServer := nf.HealthyAPIServer()
	if nodes := nf.SSHConnected(nf.KubeletUnrecognized(nf.AllNodes())); len(nodes) > 0 {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, k8s.KubeletRestartOp(nodes[:max], c.Name, c.Options.Kubelet, cs.NodeStatuses))
	}
	if nodes := nf.SSHConnected(nf.KubeletStopped(nf.AllNodes())); len(nodes) > 0 {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, k8s.KubeletBootOp(nodes[:max], nf.RegisteredNodes(nodes[:max]), apiServer, c.Name, c.Options.Kubelet, cs.NodeStatuses))
	}
	if nodes := nf.SSHConnected(nf.KubeletOutdated(nf.AllNodes())); len(nodes) > 0 && c.Options.Kubelet.InPlaceUpdate {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, k8s.KubeletRestartOp(nodes[:max], c.Name, c.Options.Kubelet, cs.NodeStatuses))
	}
	if nodes := nf.SSHConnected(nf.ProxyStopped(nf.AllNodes())); len(nodes) > 0 {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, k8s.KubeProxyBootOp(nodes[:max], images.Kubernetes, c.Name, "", c.Options.Proxy))
	}
	if nodes := nf.SSHConnected(nf.ProxyOutdated(nf.AllNodes(), c.Options.Proxy)); len(nodes) > 0 {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, k8s.KubeProxyRestartOp(nodes[:max], images.Kubernetes, c.Name, "", c.Options.Proxy))
	}
	if nodes := nf.SSHConnected(nf.ProxyRunningUnexpectedly(nf.AllNodes())); len(nodes) > 0 {
		max := min(len(nodes), maxConcurrentUpdates)
		ops = append(ops, op.ProxyStopOp(nodes[:max]))
	}
	return ops
}

func etcdMaintOp(c *cke.Cluster, nf *NodeFilter) cke.Operator {
	// this function is called only when all the CPs are reachable.
	// so, filtering by SSHConnected() is not required.

	if members := nf.EtcdNonClusterMembers(false); len(members) > 0 {
		return etcd.RemoveMemberOp(nf.ControlPlaneNodes(), members)
	}
	if nodes, ids := nf.EtcdNonCPMembers(false); len(nodes) > 0 {
		return etcd.DestroyMemberOp(nf.ControlPlaneNodes(), nf.SSHConnected(nodes), ids)
	}
	if nodes := nf.EtcdUnstartedMembers(); len(nodes) > 0 {
		return etcd.AddMemberOp(nf.ControlPlaneNodes(), nodes[0], c.Options.Etcd)
	}
	if nodes := nf.EtcdUnmarkedMembers(); len(nodes) > 0 {
		return etcd.MarkMemberOp(nodes)
	}

	if !nf.EtcdIsGood() {
		log.Warn("etcd is not good for maintenance", nil)
		// return nil to proceed to k8s maintenance.
		return nil
	}

	// Adding members or removing/restarting healthy members is done only when
	// all members are in sync.

	if nodes := nf.EtcdNewMembers(); len(nodes) > 0 {
		return etcd.AddMemberOp(nf.ControlPlaneNodes(), nodes[0], c.Options.Etcd)
	}
	if members := nf.EtcdNonClusterMembers(true); len(members) > 0 {
		return etcd.RemoveMemberOp(nf.ControlPlaneNodes(), members)
	}
	if nodes, ids := nf.EtcdNonCPMembers(true); len(nodes) > 0 {
		return etcd.DestroyMemberOp(nf.ControlPlaneNodes(), nf.SSHConnected(nodes), ids)
	}
	if nodes := nf.EtcdOutdatedMembers(); len(nodes) > 0 {
		return etcd.RestartOp(nf.ControlPlaneNodes(), nodes[0], c.Options.Etcd)
	}

	return nil
}

// etcdDefragOp returns an Operator to defragment an etcd member, if any.
func etcdDefragOp(cs *cke.ClusterStatus, nf *NodeFilter) cke.Operator {
	if cs.Etcd.AutoDefragDisabled {
		return nil
	}

	nodes := nf.EtcdFragmentedMembers()
	if len(nodes) == 0 {
		return nil
	}

	// A member does not respond while it is being defragmented, so the other
	// members need to be reliable.
	if len(nf.SSHNotConnected(nf.ControlPlaneNodes())) > 0 {
		return nil
	}
	if !nf.EtcdIsGood() {
		log.Warn("postpone defragmenting etcd because etcd is not good", nil)
		return nil
	}
	// A control plane node being rebooted or repaired may go down at any moment
	// even though it is still reachable and its etcd member is in sync.
	if controlPlaneDisrupting(cs, nf) {
		log.Warn("postpone defragmenting etcd because a control plane node is being rebooted or repaired", nil)
		return nil
	}

	return etcd.DefragOp(nf.ControlPlaneNodes(), nodes[0])
}

func k8sMaintOps(c *cke.Cluster, cs *cke.ClusterStatus, resources []cke.ResourceDefinition, nf *NodeFilter) (ops []cke.Operator) {
	ks := cs.Kubernetes
	apiServer := nf.HealthyAPIServer()

	if !ks.IsControlPlaneReady {
		return []cke.Operator{op.KubeWaitOp(apiServer)}
	}

	ops = append(ops, decideResourceOps(apiServer, c.TrustedRESTMappings, ks, resources, ks.IsReady(c))...)

	ops = append(ops, decideClusterDNSOps(apiServer, c, ks)...)

	ops = append(ops, decideNodeDNSOps(apiServer, c, ks)...)

	ops = append(ops, etcdEndpointOps(c, cs, nf, rebootNextCandidates(cs))...)

	if nodes := nf.OutdatedAttrsNodes(); len(nodes) > 0 {
		ops = append(ops, op.KubeNodeUpdateOp(apiServer, nodes))
	}

	if nodes := nf.NonClusterNodes(); len(nodes) > 0 {
		ops = append(ops, op.KubeNodeRemoveOp(apiServer, nodes))
	}

	return ops
}

func decideClusterDNSOps(apiServer *cke.Node, c *cke.Cluster, ks cke.KubernetesClusterStatus) (ops []cke.Operator) {
	desiredDNSServers := c.DNSServers
	if ks.DNSService != nil {
		switch ip := ks.DNSService.Spec.ClusterIP; ip {
		case "", "None":
		default:
			desiredDNSServers = []string{ip}
		}
	}

	kubeletConfig := k8s.GenerateKubeletConfiguration(c.Options.Kubelet, "0.0.0.0", nil)
	desiredClusterDomain := kubeletConfig.ClusterDomain

	if ks.ClusterDNS.ConfigMap == nil {
		ops = append(ops, clusterdns.CreateConfigMapOp(apiServer, desiredClusterDomain, desiredDNSServers))
	} else {
		actualConfigData := ks.ClusterDNS.ConfigMap.Data
		expectedConfig := clusterdns.ConfigMap(desiredClusterDomain, desiredDNSServers)
		if actualConfigData["Corefile"] != expectedConfig.Data["Corefile"] {
			ops = append(ops, clusterdns.UpdateConfigMapOp(apiServer, expectedConfig))
		}
	}

	return ops
}

func decideNodeDNSOps(apiServer *cke.Node, c *cke.Cluster, ks cke.KubernetesClusterStatus) (ops []cke.Operator) {
	if len(ks.ClusterDNS.ClusterIP) == 0 {
		return nil
	}

	desiredDNSServers := c.DNSServers
	if ks.DNSService != nil {
		switch ip := ks.DNSService.Spec.ClusterIP; ip {
		case "", "None":
		default:
			desiredDNSServers = []string{ip}
		}
	}

	kubeletConfig := k8s.GenerateKubeletConfiguration(c.Options.Kubelet, "0.0.0.0", nil)
	desiredClusterDomain := kubeletConfig.ClusterDomain

	if ks.NodeDNS.ConfigMap == nil {
		ops = append(ops, nodedns.CreateConfigMapOp(apiServer, ks.ClusterDNS.ClusterIP, desiredClusterDomain, desiredDNSServers))
	} else {
		actualConfigData := ks.NodeDNS.ConfigMap.Data
		expectedConfig := nodedns.ConfigMap(ks.ClusterDNS.ClusterIP, desiredClusterDomain, desiredDNSServers, true)
		if actualConfigData["unbound.conf"] != expectedConfig.Data["unbound.conf"] {
			ops = append(ops, nodedns.UpdateConfigMapOp(apiServer, expectedConfig))
		}
	}

	return ops
}

type endpointParams struct {
	namespace   string
	name        string
	readyIPs    []string
	notReadyIPs []string
	port        int32
	portName    string
	serviceName string
}

func masterEndpointOps(c *cke.Cluster, cs *cke.ClusterStatus, nf *NodeFilter, markedAsNotReadyIPs []string) []cke.Operator {
	var readyIPs, notReadyIPs []string

	for _, n := range nf.APIServerHealthy(nf.ControlPlaneNodes()) {
		if rebootProcessing(cs, n.Address) || slices.Contains(markedAsNotReadyIPs, n.Address) {
			notReadyIPs = append(notReadyIPs, n.Address)
		} else {
			readyIPs = append(readyIPs, n.Address)
		}
	}
	for _, n := range nf.APIServerUnhealthy(nf.ControlPlaneNodes()) {
		notReadyIPs = append(notReadyIPs, n.Address)
	}

	ep := &endpointParams{}
	ep.namespace = metav1.NamespaceDefault
	ep.name = op.KubernetesEndpointsName
	ep.readyIPs = readyIPs
	ep.notReadyIPs = notReadyIPs
	ep.portName = "https"
	ep.port = cke.APIServerPort
	ep.serviceName = op.KubernetesServiceName

	return decideEpEpsOps(ep, cs.Kubernetes.MasterEndpoints, cs.Kubernetes.MasterEndpointSlice, nf.HealthyAPIServer())
}

func etcdEndpointOps(c *cke.Cluster, cs *cke.ClusterStatus, nf *NodeFilter, markedAsNotReadyIPs []string) (ops []cke.Operator) {
	// Endpoints needs a corresponding Service.
	// If an Endpoints lacks such a Service, it will be removed.
	// https://github.com/kubernetes/kubernetes/blob/b7c2d923ef4e166b9572d3aa09ca72231b59b28b/pkg/controller/endpoint/endpoints_controller.go#L392-L397
	svcOp := decideEtcdServiceOps(nf.HealthyAPIServer(), cs.Kubernetes.EtcdService)
	if svcOp != nil {
		ops = append(ops, svcOp)
	}

	var readyIPs, notReadyIPs []string
	for _, n := range nf.ControlPlaneNodes() {
		if rebootProcessing(cs, n.Address) || slices.Contains(markedAsNotReadyIPs, n.Address) {
			notReadyIPs = append(notReadyIPs, n.Address)
		} else {
			readyIPs = append(readyIPs, n.Address)
		}
	}

	ep := &endpointParams{}
	ep.namespace = metav1.NamespaceSystem
	ep.name = op.EtcdEndpointsName
	ep.readyIPs = readyIPs
	ep.notReadyIPs = notReadyIPs
	ep.port = cke.EtcdClientPort
	ep.serviceName = op.EtcdServiceName

	ops = append(ops, decideEpEpsOps(ep, cs.Kubernetes.EtcdEndpoints, cs.Kubernetes.EtcdEndpointSlice, nf.HealthyAPIServer())...)

	return ops
}

//nolint:staticcheck // code for Endpoints will be removed later
func decideEpEpsOps(expect *endpointParams, actualEP *corev1.Endpoints, actualEPS *discoveryv1.EndpointSlice, apiserver *cke.Node) []cke.Operator {
	var ops []cke.Operator

	readyAddresses := make([]corev1.EndpointAddress, len(expect.readyIPs))
	for i, ip := range expect.readyIPs {
		readyAddresses[i] = corev1.EndpointAddress{
			IP: ip,
		}
	}
	notReadyAddresses := make([]corev1.EndpointAddress, len(expect.notReadyIPs))
	for i, ip := range expect.notReadyIPs {
		notReadyAddresses[i] = corev1.EndpointAddress{
			IP: ip,
		}
	}

	//nolint:staticcheck // code for Endpoints will be removed later
	ep := &corev1.Endpoints{}
	ep.Namespace = expect.namespace
	ep.Name = expect.name
	ep.Labels = map[string]string{
		"endpointslice.kubernetes.io/skip-mirror": "true",
	}
	//nolint:staticcheck // code for Endpoints will be removed later
	ep.Subsets = []corev1.EndpointSubset{
		{
			Addresses:         readyAddresses,
			NotReadyAddresses: notReadyAddresses,
			Ports: []corev1.EndpointPort{
				{
					Name: expect.portName,
					Port: expect.port,
				},
			},
		},
	}
	epOp := decideEpOp(ep, actualEP, apiserver)
	if epOp != nil {
		ops = append(ops, epOp)
	}

	ready := make(map[string]bool)
	for _, ip := range expect.readyIPs {
		ready[ip] = true
	}
	for _, ip := range expect.notReadyIPs {
		ready[ip] = false
	}
	addrs := slices.Concat(expect.readyIPs, expect.notReadyIPs)
	slices.Sort(addrs)
	addrs = slices.Compact(addrs)

	eps := &discoveryv1.EndpointSlice{}
	eps.Namespace = expect.namespace
	eps.Name = expect.name
	eps.Labels = map[string]string{
		"endpointslice.kubernetes.io/managed-by": "cke.cybozu.com",
		"kubernetes.io/service-name":             expect.serviceName,
	}
	eps.AddressType = discoveryv1.AddressTypeIPv4
	eps.Endpoints = make([]discoveryv1.Endpoint, len(addrs))
	for i, ip := range addrs {
		eps.Endpoints[i] = discoveryv1.Endpoint{
			Addresses:  []string{ip},
			Conditions: discoveryv1.EndpointConditions{Ready: new(ready[ip])},
		}
	}
	eps.Ports = []discoveryv1.EndpointPort{
		{
			Name: &expect.portName,
			Port: &expect.port,
		},
	}
	epsOp := decideEpsOp(eps, actualEPS, apiserver)
	if epsOp != nil {
		ops = append(ops, epsOp)
	}

	return ops
}

//nolint:staticcheck // code for Endpoints will be removed later
func decideEpOp(expect, actual *corev1.Endpoints, apiServer *cke.Node) cke.Operator {
	if actual == nil {
		return op.KubeEndpointsCreateOp(apiServer, expect)
	}

	updateOp := op.KubeEndpointsUpdateOp(apiServer, expect)
	if len(actual.Subsets) != 1 {
		return updateOp
	}

	for k, v := range expect.Labels {
		if actual.Labels[k] != v {
			return updateOp
		}
	}

	subset := actual.Subsets[0]
	expectPort := expect.Subsets[0].Ports[0]
	if len(subset.Ports) != 1 || subset.Ports[0].Name != expectPort.Name || subset.Ports[0].Port != expectPort.Port {
		return updateOp
	}

	if !sameEndpointIPs(subset.Addresses, expect.Subsets[0].Addresses) ||
		!sameEndpointIPs(subset.NotReadyAddresses, expect.Subsets[0].NotReadyAddresses) {
		return updateOp
	}

	return nil
}

// sameEndpointIPs returns true if a and b have the same IPs, including duplicates.
func sameEndpointIPs(a, b []corev1.EndpointAddress) bool {
	ipsOf := func(addrs []corev1.EndpointAddress) []string {
		ips := make([]string, len(addrs))
		for i, addr := range addrs {
			ips[i] = addr.IP
		}
		slices.Sort(ips)
		return ips
	}
	return slices.Equal(ipsOf(a), ipsOf(b))
}

func decideEpsOp(expect, actual *discoveryv1.EndpointSlice, apiServer *cke.Node) cke.Operator {
	if actual == nil {
		return op.KubeEndpointSliceCreateOp(apiServer, expect)
	}

	updateOp := op.KubeEndpointSliceUpdateOp(apiServer, expect)

	for k, v := range expect.Labels {
		if actual.Labels[k] != v {
			return updateOp
		}
	}

	if actual.AddressType != expect.AddressType {
		return updateOp
	}

	if len(actual.Endpoints) != len(expect.Endpoints) {
		return updateOp
	}
	for i := range actual.Endpoints {
		actualEP := actual.Endpoints[i]
		expectEP := expect.Endpoints[i]

		if actualEP.Conditions.Ready == nil || *actualEP.Conditions.Ready != *expectEP.Conditions.Ready {
			return updateOp
		}

		if len(actualEP.Addresses) != len(expectEP.Addresses) {
			return updateOp
		}

		addresses := make(map[string]bool)
		for _, a := range expectEP.Addresses {
			addresses[a] = true
		}
		for _, a := range actualEP.Addresses {
			if !addresses[a] {
				return updateOp
			}
		}
	}

	if len(actual.Ports) != 1 {
		return updateOp
	}
	if actual.Ports[0].Name == nil || *actual.Ports[0].Name != *expect.Ports[0].Name {
		return updateOp
	}
	if actual.Ports[0].Port == nil || *actual.Ports[0].Port != *expect.Ports[0].Port {
		return updateOp
	}

	return nil
}

func decideEtcdServiceOps(apiServer *cke.Node, svc *corev1.Service) cke.Operator {
	if svc == nil {
		return op.KubeEtcdServiceCreateOp(apiServer)
	}

	updateOp := op.KubeEtcdServiceUpdateOp(apiServer)

	if len(svc.Spec.Ports) != 1 {
		return updateOp
	}
	if svc.Spec.Ports[0].Port != cke.EtcdClientPort {
		return updateOp
	}
	if svc.Spec.Type != corev1.ServiceTypeClusterIP {
		return updateOp
	}
	if svc.Spec.ClusterIP != corev1.ClusterIPNone {
		return updateOp
	}

	return nil
}

func decideResourceOps(apiServer *cke.Node, trustedMappings []cke.TrustedRESTMapping, ks cke.KubernetesClusterStatus, resources []cke.ResourceDefinition, isReady bool) (ops []cke.Operator) {
	for _, res := range static.Resources {
		// To avoid thundering herd problem. Deployments need to be created only after enough nodes become ready.
		if res.Kind == cke.KindDeployment && !isReady {
			continue
		}
		status, ok := ks.ResourceStatuses[res.Key]
		if !ok || res.NeedUpdate(&status) {
			ops = append(ops, op.ResourceApplyOp(apiServer, res, !status.HasBeenSSA, trustedMappings))
		}
	}
	for _, res := range resources {
		if res.Kind == cke.KindDeployment && !isReady {
			continue
		}
		status, ok := ks.ResourceStatuses[res.Key]
		if !ok || res.NeedUpdate(&status) {
			ops = append(ops, op.ResourceApplyOp(apiServer, res, !status.HasBeenSSA, trustedMappings))
		}
	}
	return ops
}

func cleanOps(c *cke.Cluster, nf *NodeFilter) (ops []cke.Operator) {
	var apiServers, controllerManagers, schedulers, etcds, etcdRivers []*cke.Node

	for _, n := range c.Nodes {
		if !nf.status.NodeStatuses[n.Address].SSHConnected || n.ControlPlane {
			continue
		}

		st := nf.nodeStatus(n)
		if st.Etcd.Running && nf.EtcdIsGood() {
			etcds = append(etcds, n)
		}
		if st.APIServer.Running {
			apiServers = append(apiServers, n)
		}
		if st.ControllerManager.Running {
			controllerManagers = append(controllerManagers, n)
		}
		if st.Scheduler.Running {
			schedulers = append(schedulers, n)
		}
		if st.EtcdRivers.Running {
			etcdRivers = append(etcdRivers, n)
		}
	}

	if len(apiServers) > 0 {
		ops = append(ops, op.APIServerStopOp(apiServers))
	}
	if len(controllerManagers) > 0 {
		ops = append(ops, op.ControllerManagerStopOp(controllerManagers))
	}
	if len(schedulers) > 0 {
		ops = append(ops, op.SchedulerStopOp(schedulers))
	}
	if len(etcds) > 0 {
		ops = append(ops, op.EtcdStopOp(etcds))
	}
	if len(etcdRivers) > 0 {
		ops = append(ops, op.EtcdRiversStopOp(etcdRivers))
	}
	return ops
}

func repairOps(c *cke.Cluster, cs *cke.ClusterStatus, constraints *cke.Constraints, nf *NodeFilter) (ops []cke.Operator, phaseRepair bool) {
	rqs := &cs.RepairQueue

	// Sort/filter entries to limit the number of concurrent repairs.
	// - Entries being deleted are dequeued unconditionally.
	// - Succeeded/failed entries are left unchanged.
	// - Entries just repaired are moved to succeeded status.
	// - Entries already being processed have higher priority than newly queued entries.
	//     - Entries waiting for unexpired drain-retry-timeout are filtered out.
	//     - Other types of timeout-wait are considered as "being processed" and
	//         taken into account for the concurrency limits.
	// - Entries for the API servers have higher priority.
	apiServers := make(map[string]bool)
	for _, cp := range nf.ControlPlaneNodes() {
		apiServers[cp.Address] = true
	}

	now := time.Now()

	processingApiEntries := []*cke.RepairQueueEntry{}
	processingOtherEntries := []*cke.RepairQueueEntry{}
	queuedApiEntries := []*cke.RepairQueueEntry{}
	queuedOtherEntries := []*cke.RepairQueueEntry{}
	for _, entry := range rqs.Entries {
		if entry.Deleted {
			ops = append(ops, op.RepairDequeueOp(entry))
			continue
		}
		if entry.HasFinished() {
			continue
		}
		if rqs.RepairCompleted[entry.Address] {
			ops = append(ops, op.RepairFinishOp(entry, true, c))
			continue
		}
		switch entry.Status {
		case cke.RepairStatusQueued:
			if apiServers[entry.Address] {
				queuedApiEntries = append(queuedApiEntries, entry)
			} else {
				queuedOtherEntries = append(queuedOtherEntries, entry)
			}
		case cke.RepairStatusProcessing:
			if entry.StepStatus == cke.RepairStepStatusWaiting && entry.DrainBackOffExpire.After(now) {
				continue
			}
			if apiServers[entry.Address] {
				processingApiEntries = append(processingApiEntries, entry)
			} else {
				processingOtherEntries = append(processingOtherEntries, entry)
			}
		}
	}

	sortedEntries := []*cke.RepairQueueEntry{}
	sortedEntries = append(sortedEntries, processingApiEntries...)
	sortedEntries = append(sortedEntries, processingOtherEntries...)
	sortedEntries = append(sortedEntries, queuedApiEntries...)
	sortedEntries = append(sortedEntries, queuedOtherEntries...)

	// Rules:
	// - One machine must not be repaired by two or more entries at a time.
	// - API servers must be repaired one by one.
	// - API server must not be repaired while another API server is being rebooted.
	//     - This rule can be satisfied by this repair decision function alone,
	//         because reboot is blocked when this function execute repair operation.
	// - API server should be repaired with higher priority than worker/non-cluster nodes.
	//     - This rule is not so important because a seriously unreachable API server
	//         will be replaced before being repaired.
	// - API server may be repaired simultaneously with worker/non-cluster nodes.
	processed := make(map[string]bool)

	const maxConcurrentApiServerRepairs = 1
	maxConcurrentRepairs := cke.DefaultMaxConcurrentRepairs
	if c.Repair.MaxConcurrentRepairs != nil {
		maxConcurrentRepairs = *c.Repair.MaxConcurrentRepairs
	}
	concurrentApiServerRepairs := 0
	concurrentRepairs := 0

	rebootingApiServers := make(map[string]bool)
	for _, cp := range nf.ControlPlaneNodes() {
		if rebootProcessing(cs, cp.Nodename()) {
			rebootingApiServers[cp.Address] = true
		}
	}

	evictionTimeoutSeconds := cke.DefaultRepairEvictionTimeoutSeconds
	if c.Repair.EvictionTimeoutSeconds != nil {
		evictionTimeoutSeconds = *c.Repair.EvictionTimeoutSeconds
	}
	evictionStartLimit := now.Add(time.Duration(-evictionTimeoutSeconds) * time.Second)

	for _, entry := range sortedEntries {
		if concurrentRepairs >= maxConcurrentRepairs {
			break
		}
		if processed[entry.Address] {
			continue
		}
		if apiServers[entry.Address] {
			if concurrentApiServerRepairs >= maxConcurrentApiServerRepairs ||
				len(rebootingApiServers) >= 2 ||
				(len(rebootingApiServers) == 1 && !rebootingApiServers[entry.Address]) {
				continue
			}
			concurrentApiServerRepairs++
		}
		concurrentRepairs++

	RUN_STEP:
		step, err := entry.GetCurrentRepairStep(c)
		if err != nil {
			if err != cke.ErrRepairStepOutOfRange {
				log.Warn("failed to get executing repair step", map[string]any{
					log.FnError:    err,
					"index":        entry.Index,
					"address":      entry.Address,
					"operation":    entry.Operation,
					"machine_type": entry.MachineType,
					"step":         entry.Step,
				})
				continue
			}
			// Though ErrRepairStepOutOfRange may be caused by real misconfiguration,
			// e.g., by decreasing "repair_steps" in cluster.yaml, we treat the error
			// as the end of the steps for simplicity.
			ops = append(ops, op.RepairFinishOp(entry, false, c))
			continue
		}

		phaseRepair = true // true even when op is not appended

		switch entry.StepStatus {
		case cke.RepairStepStatusWaiting:
			if !rqs.Enabled {
				continue
			}
			if !(step.NeedDrain && entry.IsInCluster()) {
				ops = append(ops, op.RepairExecuteOp(entry, step, c))
				continue
			}
			// DrainBackOffExpire has been confirmed, so start drain now.
			ops = append(ops, op.RepairDrainStartOp(nf.HealthyAPIServer(), entry, &c.Repair))
		case cke.RepairStepStatusDraining:
			if !rqs.Enabled {
				ops = append(ops, op.RepairDrainTimeoutOp(entry))
				continue
			}
			if rqs.DrainCompleted[entry.Address] {
				ops = append(ops, op.RepairExecuteOp(entry, step, c))
				continue
			}
			if entry.LastTransitionTime.Before(evictionStartLimit) {
				ops = append(ops, op.RepairDrainTimeoutOp(entry))
			}
			// Wait for drain completion until timeout.
		case cke.RepairStepStatusWatching:
			// Repair incompletion has been confirmed.
			if step.WatchSeconds == nil ||
				entry.LastTransitionTime.Add(time.Duration(*step.WatchSeconds)*time.Second).Before(now) {
				entry.Step++
				entry.StepStatus = cke.RepairStepStatusWaiting
				goto RUN_STEP
			}
			// Wait for repair completion until timeout.
		}
	}

	if len(ops) > 0 {
		phaseRepair = true
	}
	return ops, phaseRepair
}

func rebootOps(c *cke.Cluster, cs *cke.ClusterStatus, constraints *cke.Constraints, nf *NodeFilter) (ops []cke.Operator) {
	if len(cs.RebootQueue.RebootCancelled) > 0 {
		ops = append(ops, op.RebootCancelOp(cs.RebootQueue.RebootCancelled))
	}
	if len(cs.RebootQueue.RebootDequeued) > 0 {
		ops = append(ops, op.RebootDequeueOp(cs.RebootQueue.RebootDequeued))
	}
	if len(ops) > 0 {
		return ops
	}

	if !cs.RebootQueue.Enabled {
		return nil
	}
	if len(cs.RebootQueue.Entries) == 0 {
		return nil
	}
	if len(c.Reboot.RebootCommand) == 0 {
		log.Warn("reboot command is not specified in the cluster configuration", nil)
		return nil
	}
	if len(c.Reboot.BootCheckCommand) == 0 {
		log.Warn("boot check command is not specified in the cluster configuration", nil)
		return nil
	}

	if len(cs.RebootQueue.DrainCompleted) > 0 {
		// After eviction of normal pods, evict "OnDelete" daemonset pods.
		ops = append(ops, op.RebootDeleteDaemonSetPodOp(nf.HealthyAPIServer(), cs.RebootQueue.DrainCompleted, &c.Reboot))
		ops = append(ops, op.RebootRebootOp(nf.HealthyAPIServer(), cs.RebootQueue.DrainCompleted, &c.Reboot))
	}
	if len(cs.RebootQueue.NextCandidates) > 0 {
		allNodes := nf.AllNodes()
		sshCheckNodes := make([]*cke.Node, 0, len(allNodes))
		for _, node := range allNodes {
			if !rebootProcessing(cs, node.Address) {
				sshCheckNodes = append(sshCheckNodes, node)
			}
		}
		if len(nf.SSHNotConnected(sshCheckNodes)) > constraints.RebootMaximumUnreachable {
			log.Warn("cannot reboot nodes because too many nodes are unreachable", nil)
		} else {
			ops = append(ops, op.RebootDrainStartOp(nf.HealthyAPIServer(), cs.RebootQueue.NextCandidates, &c.Reboot))
		}
	}
	if len(cs.RebootQueue.DrainTimedout) > 0 {
		ops = append(ops, op.RebootDrainTimeoutOp(cs.RebootQueue.DrainTimedout))
	}

	return ops
}

func rebootUncordonOp(cs *cke.ClusterStatus, nf *NodeFilter) cke.Operator {
	attrNodes := nf.CordonedNodes()
	if len(attrNodes) == 0 {
		return nil
	}
	nodes := make([]string, 0, len(attrNodes))
	for _, n := range attrNodes {
		if rebootProcessing(cs, n.Name) || repairProcessing(cs, n.Name) {
			continue
		}
		nodes = append(nodes, n.Name)
	}
	if len(nodes) == 0 {
		return nil
	}
	return op.RebootUncordonOp(nf.HealthyAPIServer(), nodes)
}

func rebootProcessing(cs *cke.ClusterStatus, node string) bool {
	if !cs.RebootQueue.Enabled {
		return false
	}

	for _, entry := range cs.RebootQueue.Entries {
		if entry.Node != node {
			continue
		}
		switch entry.Status {
		case cke.RebootStatusDraining, cke.RebootStatusRebooting:
			return true
		default:
			return false
		}
	}
	return false
}

func rebootNextCandidates(cs *cke.ClusterStatus) []string {
	if !cs.RebootQueue.Enabled {
		return nil
	}

	ret := []string{}
	for _, entry := range cs.RebootQueue.NextCandidates {
		ret = append(ret, entry.Node)
	}
	return ret
}

// controlPlaneDisrupting returns true if a control plane node is being
// rebooted or repaired.
func controlPlaneDisrupting(cs *cke.ClusterStatus, nf *NodeFilter) bool {
	cps := make(map[string]bool)
	for _, n := range nf.ControlPlaneNodes() {
		cps[n.Address] = true
	}
	for _, entry := range cs.RebootQueue.Entries {
		if !cps[entry.Node] {
			continue
		}
		if entry.Status == cke.RebootStatusDraining || entry.Status == cke.RebootStatusRebooting {
			return true
		}
	}
	for _, entry := range cs.RepairQueue.Entries {
		if !cps[entry.Address] {
			continue
		}
		if entry.Status == cke.RepairStatusProcessing {
			return true
		}
	}
	return false
}

func repairProcessing(cs *cke.ClusterStatus, nodename string) bool {
	for _, entry := range cs.RepairQueue.Entries {
		if entry.IsInCluster() && entry.Nodename == nodename &&
			entry.Status == cke.RepairStatusProcessing &&
			(entry.StepStatus == cke.RepairStepStatusDraining || entry.StepStatus == cke.RepairStepStatusWatching) {
			return true
		}
	}
	return false
}
