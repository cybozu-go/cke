package sabakan

const (
	// CKELabelRole is the label name to specify node's role
	CKELabelRole = "cke.cybozu.com/role"

	// SabakanLabelSkipNodeJoin is the name of the sabakan machine label.
	// A machine having this label with the value SabakanLabelSkipNodeJoinValue is not newly added to the cluster as a Kubernetes node.
	// Nodes already in the cluster are not removed.
	SabakanLabelSkipNodeJoin = "skip-k8s-node-join"

	// SabakanLabelSkipNodeJoinValue is the value that enables SabakanLabelSkipNodeJoin.
	SabakanLabelSkipNodeJoinValue = "true"
)
