package localproxy

import (
	"bytes"
	"slices"

	"github.com/cybozu-go/cke"
	"github.com/cybozu-go/cke/internal/images"
	"github.com/cybozu-go/cke/internal/op/k8s"
)

func decideOps(c *cke.Cluster, currentAP string, st *status) (newAP string, ops []cke.Operator) {
	if len(st.apiServers) == 0 {
		return
	}

	newAP = st.apiServers[0]
	if slices.Contains(st.apiServers, currentAP) {
		newAP = currentAP
	}

	apURL := cke.APIServerURL(newAP)

	if !st.proxyRunning {
		ops = append(ops, k8s.KubeProxyBootOp(ckeNodes, images.LocalProxyKubernetes, c.Name, apURL, c.Options.Proxy))
	} else {
		if newAP != currentAP || !images.LocalProxyKubernetes.MatchesRef(st.proxyImage) {
			ops = append(ops, k8s.KubeProxyRestartOp(ckeNodes, images.LocalProxyKubernetes, c.Name, apURL, c.Options.Proxy))
		}
	}

	if !st.unboundRunning {
		ops = append(ops, &unboundBootOp{conf: st.desiredUnboundConf})
		return
	}

	if !bytes.Equal(st.unboundConf, st.desiredUnboundConf) || !images.LocalProxyUnbound.MatchesRef(st.unboundImage) {
		ops = append(ops, &unboundRestartOp{conf: st.desiredUnboundConf})
	}

	return
}
