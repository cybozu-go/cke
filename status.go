package cke

import (
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	proxyv1alpha1 "k8s.io/kube-proxy/config/v1alpha1"
	schedulerv1 "k8s.io/kube-scheduler/config/v1"
	kubeletv1beta1 "k8s.io/kubelet/config/v1beta1"
)

// EtcdClusterStatus is the status of the etcd cluster.
type EtcdClusterStatus struct {
	IsHealthy     bool
	Members       map[string]*etcdserverpb.Member
	InSyncMembers map[string]bool
	// MemberStatuses has the statuses of the members that responded.
	// Keys are the same as Members.
	MemberStatuses map[string]EtcdMemberStatus
	// AutoDefragDisabled is true if automatic defragmentation is disabled.
	AutoDefragDisabled bool
}

// EtcdMemberStatus is the status of an etcd member.
type EtcdMemberStatus struct {
	IsLeader bool
	// DBSize is the size of the backend database physically allocated, in bytes.
	DBSize int64
	// DBSizeInUse is the size of the backend database logically in use, in bytes.
	DBSizeInUse int64
	// DBSizeQuota is the quota of the size of the backend database, in bytes.
	DBSizeQuota int64
}

// ClusterDNSStatus contains cluster resolver status.
type ClusterDNSStatus struct {
	ConfigMap *corev1.ConfigMap
	ClusterIP string
}

// NodeDNSStatus contains node local resolver status.
type NodeDNSStatus struct {
	ConfigMap *corev1.ConfigMap
}

// KubernetesClusterStatus contains kubernetes cluster configurations
type KubernetesClusterStatus struct {
	IsControlPlaneReady bool
	Nodes               []corev1.Node
	DNSService          *corev1.Service
	ClusterDNS          ClusterDNSStatus
	NodeDNS             NodeDNSStatus
	//nolint:staticcheck // code for Endpoints will be removed later
	MasterEndpoints     *corev1.Endpoints
	MasterEndpointSlice *discoveryv1.EndpointSlice
	EtcdService         *corev1.Service
	//nolint:staticcheck // code for Endpoints will be removed later
	EtcdEndpoints     *corev1.Endpoints
	EtcdEndpointSlice *discoveryv1.EndpointSlice
	ResourceStatuses  map[string]ResourceStatus
}

// ResourceStatus represents the status of registered K8s resources
type ResourceStatus struct {
	// Annotations is the copy of metadata.annotations
	Annotations map[string]string
	// HasBeenSSA indicates that this resource has been already updated by server-side apply
	HasBeenSSA bool
}

// IsReady returns the cluster condition whether or not Pod can be scheduled
func (s KubernetesClusterStatus) IsReady(cluster *Cluster) bool {
	if !s.IsControlPlaneReady {
		return false
	}
	clusterNodesSize := len(cluster.Nodes)
	if clusterNodesSize == 0 {
		return false
	}
	currentReady := 0
	for _, n := range s.Nodes {
		for _, cond := range n.Status.Conditions {
			if cond.Type != corev1.NodeReady {
				continue
			}
			if cond.Status == corev1.ConditionTrue {
				currentReady++
				break
			}
		}
	}
	return clusterNodesSize/2 < currentReady
}

// SetResourceStatus sets status of the resource.
func (s KubernetesClusterStatus) SetResourceStatus(rkey string, ann map[string]string, isManaged bool) {
	s.ResourceStatuses[rkey] = ResourceStatus{Annotations: ann, HasBeenSSA: isManaged}
}

// ClusterStatus represents the working cluster status.
// The structure reflects Cluster, of course.
type ClusterStatus struct {
	ConfigVersion string
	NodeStatuses  map[string]*NodeStatus // keys are IP address strings.

	Etcd        EtcdClusterStatus
	Kubernetes  KubernetesClusterStatus
	RepairQueue RepairQueueStatus
	RebootQueue RebootQueueStatus
}

// NodeStatus status of a node.
type NodeStatus struct {
	SSHConnected      bool
	Etcd              EtcdStatus
	Rivers            ServiceStatus
	EtcdRivers        ServiceStatus
	APIServer         KubeComponentStatus
	ControllerManager KubeComponentStatus
	Scheduler         SchedulerStatus
	Proxy             ProxyStatus
	Kubelet           KubeletStatus
}

// ServiceStatus represents statuses of a service.
//
// If Running is false, the service is not running on the node.
// ExtraXX are extra parameters of the running service, if any.
type ServiceStatus struct {
	Running       bool
	Image         string
	BuiltInParams ServiceParams
	ExtraParams   ServiceParams
}

// EtcdStatus is the status of kubelet.
type EtcdStatus struct {
	ServiceStatus
	HasData       bool
	IsAddedMember bool
}

// KubeComponentStatus represents service status and endpoint's health
type KubeComponentStatus struct {
	ServiceStatus
	IsHealthy bool
}

// SchedulerStatus represents kube-scheduler status and health
type SchedulerStatus struct {
	ServiceStatus
	IsHealthy bool
	Config    *schedulerv1.KubeSchedulerConfiguration
}

// KubeletStatus represents kubelet status and health
type KubeletStatus struct {
	ServiceStatus
	IsHealthy bool
	Config    *kubeletv1beta1.KubeletConfiguration
}

// ProxyStatus represents kubelet status and health
type ProxyStatus struct {
	ServiceStatus
	IsHealthy bool
	Config    *proxyv1alpha1.KubeProxyConfiguration
}

// RepairQueueStatus represents repair queue status
type RepairQueueStatus struct {
	Enabled         bool
	Entries         []*RepairQueueEntry
	RepairCompleted map[string]bool
	DrainCompleted  map[string]bool
}

// RebootQueueStatus represents reboot queue status
type RebootQueueStatus struct {
	Enabled         bool
	Entries         []*RebootQueueEntry
	NextCandidates  []*RebootQueueEntry
	DrainCompleted  []*RebootQueueEntry
	DrainTimedout   []*RebootQueueEntry
	RebootDequeued  []*RebootQueueEntry
	RebootCancelled []*RebootQueueEntry
}
