package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
)

const (
	namespace = "cke"
)

var leader = prometheus.NewGauge(
	prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "leader",
		Help:      "1 if this server is the leader of CKE.",
	},
)

var operationPhase = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "operation_phase",
		Help:      "The phase where CKE is currently operating.",
	},
	[]string{"phase"},
)

var operationPhaseTimestampSeconds = prometheus.NewGauge(
	prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "operation_phase_timestamp_seconds",
		Help:      "The Unix timestamp when operation_phase was last updated.",
	},
)

var rebootQueueEnabled = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "reboot_queue_enabled"),
	"1 if reboot queue is enabled.",
	nil,
	nil,
)

var rebootQueueEntries = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "reboot_queue_entries"),
	"The number of reboot queue entries remaining.",
	nil,
	nil,
)

var rebootQueueItems = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "reboot_queue_items"),
	"The number of reboot queue entries remaining per status.",
	[]string{"status"},
	nil,
)

var rebootQueueRunning = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "reboot_queue_running"),
	"1 if reboot queue is enabled and the queue is not empty.",
	nil,
	nil,
)

var nodeRebootStatus = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "node_reboot_status"),
	"The reboot status of a node.",
	[]string{"node", "status"},
	nil,
)

var repairQueueEnabled = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "repair_queue_enabled"),
	"1 if repair queue is enabled.",
	nil,
	nil,
)

var autoRepairEnabled = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "auto_repair_enabled"),
	"1 if auto repair is enabled.",
	nil,
	nil,
)

var repairQueueItems = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "repair_queue_items"),
	"The number of repair queue entries remaining per status.",
	[]string{"status"},
	nil,
)

var repairQueueEntries = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "repair_queue_entries"),
	"Information about repair queue entries.",
	[]string{"index", "address", "operation", "status", "step"},
	nil,
)

var machineRepairStatus = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "", "machine_repair_status"),
	"The repair status of a machine.",
	[]string{"address", "status"},
	nil,
)

var sabakanIntegrationSuccessful = prometheus.NewGauge(
	prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "sabakan_integration_successful",
		Help:      "1 if sabakan-integration satisfies constraints.",
	},
)

var sabakanIntegrationTimestampSeconds = prometheus.NewGauge(
	prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "sabakan_integration_timestamp_seconds",
		Help:      "The Unix timestamp when sabakan_integration_successful was last updated.",
	},
)

var sabakanWorkers = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "sabakan_workers",
		Help:      "The number of worker nodes for each role.",
	},
	[]string{"role"},
)

var sabakanUnusedMachines = prometheus.NewGauge(
	prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "sabakan_unused_machines",
		Help:      "The number of unused machines.",
	},
)

var sabakanSkipNodeJoinNodes = prometheus.NewGauge(
	prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "sabakan_skip_node_join_nodes",
		Help:      "The number of existing nodes whose machine has the skip-k8s-node-join label.",
	},
)
