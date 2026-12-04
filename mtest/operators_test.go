package mtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kubeletv1beta1 "k8s.io/kubelet/config/v1beta1"

	"github.com/cybozu-go/cke"
	"github.com/cybozu-go/cke/internal/images"
)

func testOperators() {
	AfterEach(initializeControlPlane)

	It("run all operators / commanders", func() {
		// these operators ran already:
		// - RiversBootOp
		// - EtcdRiversBootOp
		// - EtcdBootOp
		// - APIServerBootOp
		// - ControllerManagerBootOp
		// - SchedulerBootOp
		// - KubeletBootOp
		// - KubeProxyBootOp
		// - KubeWaitOp
		// - KubeRBACRoleInstallOp
		// - KubeClusterDNSCreateOp
		// - KubeEtcdServiceCreateOp
		// - KubeEndpointsCreateOp

		By("Testing control plane node labels")
		for _, n := range []string{node1, node2, node3} {
			out, _, err := kubectl("get", "-o=json", "node", n)
			Expect(err).ShouldNot(HaveOccurred())
			var node corev1.Node
			err = json.Unmarshal(out, &node)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(node.Labels).Should(HaveKeyWithValue("cke.cybozu.com/master", "true"))
		}
		for _, n := range []string{node4, node5} {
			out, _, err := kubectl("get", "-o=json", "node", n)
			Expect(err).ShouldNot(HaveOccurred())
			var node corev1.Node
			err = json.Unmarshal(out, &node)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(node.Labels).ShouldNot(HaveKey("cke.cybozu.com/master"))
		}

		By("Testing default/kubernetes Endpoints")
		out, _, err := kubectl("get", "-o=json", "endpoints/kubernetes")
		Expect(err).ShouldNot(HaveOccurred())
		//nolint:staticcheck // code for Endpoints will be removed later
		var ep corev1.Endpoints
		err = json.Unmarshal(out, &ep)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(ep.Subsets).Should(HaveLen(1))
		Expect(ep.Subsets[0].Addresses).Should(ConsistOf(
			corev1.EndpointAddress{IP: node1},
			corev1.EndpointAddress{IP: node2},
			corev1.EndpointAddress{IP: node3},
		))
		Expect(ep.Subsets[0].NotReadyAddresses).Should(BeEmpty())

		By("Testing default/kubernetes EndpointSlices")
		out, _, err = kubectl("get", "-o=json", "endpointslices/kubernetes")
		Expect(err).NotTo(HaveOccurred())
		var eps discoveryv1.EndpointSlice
		err = json.Unmarshal(out, &eps)
		Expect(err).NotTo(HaveOccurred())
		Expect(eps.Endpoints).To(ConsistOf(
			discoveryv1.Endpoint{
				Addresses:  []string{node1},
				Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
			},
			discoveryv1.Endpoint{
				Addresses:  []string{node2},
				Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
			},
			discoveryv1.Endpoint{
				Addresses:  []string{node3},
				Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
			},
		))

		By("Checking images are tagged with expected digest")
		ckeImages := images.CKE()
		fullRefs := make([]string, 0, len(ckeImages))
		digestRefs := make([]string, 0, len(ckeImages))
		tagRefs := make([]string, 0, len(ckeImages))
		for _, img := range ckeImages {
			fullRefs = append(fullRefs, img.FullRef())
			digestRefs = append(digestRefs, img.DigestRef())
			tagRefs = append(tagRefs, img.TagRef())
		}
		for _, n := range []string{node1, node2, node3, node4, node5} {
			out := execSafeAt(n, "docker", "image", "list", "--digests", "--format={{.Repository}}:{{.Tag}}@{{.Digest}}")
			for image := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
				if image == "" {
					continue
				}
				Expect(image).To(BeElementOf(fullRefs),
					"node %s: image %s is not a known CKE image", n, image)
			}

			// All image pull events should reference a CKE-defined image digest
			out = execSafeAt(n, "docker", "system", "events",
				"--since", "2020-01-01T00:00:00Z",
				"--until", time.Now().UTC().Format(time.RFC3339),
				"--filter", "type=image",
				"--filter", "event=pull",
				"--format", "{{.Actor.ID}}") // <repo>@<sha256:digest>
			for pulled := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
				if pulled == "" {
					continue
				}
				Expect(pulled).To(BeElementOf(digestRefs),
					"node %s: unexpected image pull: %s", n, pulled)
			}

			// All tag events should create a CKE tag reference
			out = execSafeAt(n, "docker", "system", "events",
				"--since", "2020-01-01T00:00:00Z",
				"--until", time.Now().UTC().Format(time.RFC3339),
				"--filter", "type=image",
				"--filter", "event=tag",
				"--format", "{{.Actor.Attributes.name}}") // <repo:tag>
			for tagged := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
				if tagged == "" {
					continue
				}
				Expect(tagged).To(BeElementOf(tagRefs),
					"node %s: unexpected image tag: %s", n, tagged)
			}

			// Every CKE tag reference present on the node should carry the pinned digest
			for _, img := range ckeImages {
				out, _, err := execAt(n, "docker", "image", "inspect", "--format", "'{{join .RepoDigests \",\"}}'", img.TagRef())
				if err != nil {
					continue // not pulled on this node
				}
				Expect(strings.Split(strings.TrimSpace(string(out)), ",")).To(ContainElement(img.DigestRef()),
					"node %s: %s does not carry %s", n, img.TagRef(), img.DigestRef())
			}
		}

		By("Checking container image references")
		for _, n := range []string{node1, node2, node3, node4, node5} {
			out := execSafeAt(n, "docker", "ps", "-aq")
			containerIDs := strings.Fields(strings.TrimSpace(string(out)))
			Expect(containerIDs).NotTo(BeEmpty(), "node %s has no containers", n)

			out = execSafeAt(n, append([]string{"docker", "inspect"}, containerIDs...)...)
			var inspects []struct {
				Config struct {
					Image string `json:"Image"`
				} `json:"Config"`
				Name string `json:"Name"`
			}
			err := json.Unmarshal(out, &inspects)
			Expect(err).NotTo(HaveOccurred())
			Expect(inspects).To(HaveLen(len(containerIDs)))

			for _, inspect := range inspects {
				fmt.Fprintf(GinkgoWriter, "node=%s container=%s image=%s\n", n, inspect.Name, inspect.Config.Image)

				// Container's image should be TagRef format (repo:tag, no @sha256: digest)
				Expect(inspect.Config.Image).NotTo(ContainSubstring("@"),
					"container %s on node %s: image should be TagRef format (no digest): %s", inspect.Name, n, inspect.Config.Image)
			}
		}

		By("Stopping etcd servers")
		// this will run:
		// - EtcdStartOp
		// - EtcdWaitClusterOp
		Expect(stopCKE()).To(Succeed())
		execSafeAt(node2, "docker", "stop", "etcd")
		execSafeAt(node2, "docker", "rm", "etcd")
		execSafeAt(node3, "docker", "stop", "etcd")
		execSafeAt(node3, "docker", "rm", "etcd")
		Expect(runCKE(ckeImageURL)).To(Succeed())
		waitServerStatusCompletion()

		By("Removing a control plane node from the cluster")
		// this will run:
		// - EtcdRemoveMemberOp
		// - KubeNodeRemoveOp
		// - RiversRestartOp
		// - EtcdRiversRestartOp
		// - APIServerRestartOp
		// - KubeEndpointsUpdateOp
		Expect(stopCKE()).To(Succeed())
		ckecliSafe("constraints", "set", "control-plane-count", "2")
		cluster := getCluster(0, 1, 2)
		cluster.Nodes = append(cluster.Nodes[:1], cluster.Nodes[2:]...)
		err = ckecliClusterSet(cluster)
		Expect(err).NotTo(HaveOccurred())
		Expect(runCKE(ckeImageURL)).To(Succeed())
		waitServerStatusCompletion()

		By("Testing default/kubernetes Endpoints")
		out, _, err = kubectl("get", "-o=json", "endpoints/kubernetes")
		Expect(err).ShouldNot(HaveOccurred())
		//nolint:staticcheck // code for Endpoints will be removed later
		ep = corev1.Endpoints{}
		err = json.Unmarshal(out, &ep)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(ep.Subsets).Should(HaveLen(1))
		Expect(ep.Subsets[0].Addresses).Should(ConsistOf(
			corev1.EndpointAddress{IP: node1},
			corev1.EndpointAddress{IP: node3},
		))
		Expect(ep.Subsets[0].NotReadyAddresses).Should(BeEmpty())

		By("Testing default/kubernetes EndpointSlices")
		out, _, err = kubectl("get", "-o=json", "endpointslices/kubernetes")
		Expect(err).NotTo(HaveOccurred())
		eps = discoveryv1.EndpointSlice{}
		err = json.Unmarshal(out, &eps)
		Expect(err).NotTo(HaveOccurred())
		Expect(eps.Endpoints).To(ConsistOf(
			discoveryv1.Endpoint{
				Addresses:  []string{node1},
				Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
			},
			discoveryv1.Endpoint{
				Addresses:  []string{node3},
				Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
			},
		))

		By("Adding a new node to the cluster as a control plane")
		// this will run AddMemberOp as well as other boot/restart ops.

		// inject failure into AddMemberOp to cause leader change
		firstLeader := strings.TrimSpace(string(ckecliSafe("leader")))
		Expect(firstLeader).To(Or(Equal("host1"), Equal("host2")))
		injectFailure("etcdAfterMemberAdd")

		ckecliSafe("constraints", "set", "control-plane-count", "3")
		cluster = getCluster(0, 1, 2)
		cluster.Nodes = append(cluster.Nodes, &cke.Node{
			Address: node6,
			User:    "cybozu",
		})
		Expect(cluster.Validate(false)).NotTo(HaveOccurred())
		cluster.Options.Kubelet.BootTaints = []corev1.Taint{
			{
				Key:    "coil.cybozu.com/bootstrap",
				Effect: corev1.TaintEffectNoSchedule,
			},
		}
		clusterSetAndWait(cluster)

		// reboot node2 and node4 to check bootstrap taints
		rebootTime := time.Now()
		rebootedNodes := []string{node2, node4}
		for _, n := range rebootedNodes {
			_, _, err := execAt(n, "sudo", "systemd-run", "reboot", "-f", "-f")
			Expect(err).NotTo(HaveOccurred())
		}

		Eventually(func() error {
			for _, n := range rebootedNodes {
				err := reconnectSSH(n)
				if err != nil {
					return err
				}
				since := fmt.Sprintf("-%dmin", int(time.Since(rebootTime).Minutes()+1.0))
				stdout, _, err := execAt(n, "last", "reboot", "-s", since)
				if err != nil {
					return err
				}
				if !strings.Contains(string(stdout), "reboot") {
					return fmt.Errorf("node: %s is not still reboot", n)
				}
			}
			return nil
		}).Should(Succeed())

		waitServerStatusCompletion()

		// check node6 is added
		var status *cke.ClusterStatus
		Eventually(func() error {
			var err error
			status, _, err = getClusterStatus(cluster)
			if err != nil {
				return err
			}
			for _, n := range status.Kubernetes.Nodes {
				nodeReady := false
				for _, cond := range n.Status.Conditions {
					if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
						nodeReady = true
						break
					}
				}
				if !nodeReady {
					return errors.New("node is not ready: " + n.Name)
				}
			}
			if len(status.Kubernetes.Nodes) != len(cluster.Nodes) {
				return fmt.Errorf("nodes length should be %d, actual %d", len(cluster.Nodes), len(status.Kubernetes.Nodes))
			}
			return nil
		}).Should(Succeed())

		// check bootstrap taints for node6
		// also check bootstrap taints for node2 and node4
		// node6: case of adding new node
		// node2: case of rebooting node with prior removal of Node resource
		// node4: case of rebooting node without prior manipulation on Node resource
		Eventually(func() error {
			status, _, err := getClusterStatus(cluster)
			if err != nil {
				return err
			}
			for _, n := range status.Kubernetes.Nodes {
				if n.Name != node6 && n.Name != node2 && n.Name != node4 {
					continue
				}

				if len(n.Spec.Taints) != 1 {
					return errors.New("taints length should 1: " + n.Name)
				}
				taint := n.Spec.Taints[0]
				if taint.Key != "coil.cybozu.com/bootstrap" {
					return errors.New(`taint.Key != "coil.cybozu.com/bootstrap"`)
				}
				if taint.Value != "" {
					return errors.New("taint.Value is not empty: " + taint.Value)
				}
				if taint.Effect != corev1.TaintEffectNoSchedule {
					return errors.New("taint.Effect is not NoSchedule: " + string(taint.Effect))
				}
			}
			return nil
		}).Should(Succeed())

		// check leader change
		// AddMemberOp will not be called if degraded, and leader will not change
		newLeader := strings.TrimSpace(string(ckecliSafe("leader")))
		Expect(newLeader).To(Or(Equal("host1"), Equal("host2")))
		Expect(newLeader).NotTo(Equal(firstLeader))
		Expect(stopCKE()).To(Succeed())
		Expect(runCKE(ckeImageURL)).To(Succeed())

		By("Converting a control plane node to a worker node")
		// this will run these ops:
		// - EtcdDestroyMemberOp
		// - APIServerStopOp
		// - ControllerManagerStopOp
		// - SchedulerStopOp
		// - EtcdStopOp

		Eventually(func() error {
			stdout, _, err := ckecli("leader")
			if err != nil {
				return err
			}
			leader := strings.TrimSpace(string(stdout))
			if leader != "host1" && leader != "host2" {
				return errors.New("unexpected leader: " + leader)
			}
			firstLeader = leader
			return nil
		}).Should(Succeed())
		// inject failure into RemoveMemberOp
		injectFailure("etcdAfterMemberRemove")

		ckecliSafe("constraints", "set", "control-plane-count", "2")
		cluster = getCluster(0, 1)
		clusterSetAndWait(cluster)

		// check control plane label
		out, _, err = kubectl("get", "-o=json", "node", node3)
		Expect(err).ShouldNot(HaveOccurred())
		var node corev1.Node
		err = json.Unmarshal(out, &node)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(node.Labels).ShouldNot(HaveKey("cke.cybozu.com/master"))

		// check leader change
		// RemoveMemberOp will not be called if degraded, and leader will not change
		newLeader = strings.TrimSpace(string(ckecliSafe("leader")))
		Expect(newLeader).To(Or(Equal("host1"), Equal("host2")))
		Expect(newLeader).NotTo(Equal(firstLeader))
		Expect(stopCKE()).To(Succeed())
		Expect(runCKE(ckeImageURL)).To(Succeed())

		By("Changing service options")
		// this will run these ops:
		// - EtcdRestartOp
		// - ControllerManagerRestartOp
		// - SchedulerRestartOp
		// - KubeProxyRestartOp
		// - KubeletRestartOp
		// - KubeClusterDNSUpdateOp
		cluster.Options.Etcd.ExtraEnvvar = map[string]string{"AAA": "aaa"}
		cluster.Options.ControllerManager.ExtraEnvvar = map[string]string{"AAA": "aaa"}
		cluster.Options.Scheduler.ExtraEnvvar = map[string]string{"AAA": "aaa"}
		cluster.Options.Proxy.ExtraEnvvar = map[string]string{"AAA": "aaa"}
		cluster.Options.Kubelet.ExtraEnvvar = map[string]string{"AAA": "aaa"}
		config := &unstructured.Unstructured{}
		config.SetGroupVersionKind(kubeletv1beta1.SchemeGroupVersion.WithKind("KubeletConfiguration"))
		config.Object["clusterDomain"] = "neco.neco"
		cluster.Options.Kubelet.Config = config
		clusterSetAndWait(cluster)
	})

	It("updates Node resources", func() {
		By("adding non-existent labels, annotations, and taints")
		cluster := getCluster(0, 1, 2)
		cluster.Nodes[0].Labels = map[string]string{"label1": "value"}
		cluster.Nodes[0].Annotations = map[string]string{"annotation1": "value"}
		cluster.Nodes[0].Taints = []corev1.Taint{
			{
				Key:    "taint1",
				Value:  "value",
				Effect: corev1.TaintEffectNoSchedule,
			},
			{
				Key:    "hoge.cke.cybozu.com/foo",
				Value:  "bar",
				Effect: corev1.TaintEffectNoExecute,
			},
		}
		clusterSetAndWait(cluster)

		By("not removing existing labels, annotations, and taints")
		cluster = getCluster(0, 1, 2)
		cluster.Nodes[0].Labels = map[string]string{"label2": "value2"}
		clusterSetAndWait(cluster)

		out, stderr, err := kubectl("get", "nodes/"+node1, "-o", "json")
		Expect(err).NotTo(HaveOccurred(), "stdout: %s, stderr: %s", out, stderr)
		var node corev1.Node
		err = json.Unmarshal(out, &node)
		Expect(err).NotTo(HaveOccurred())
		Expect(node.Labels["label1"]).To(Equal("value"))
		Expect(node.Labels["label2"]).To(Equal("value2"))
		Expect(node.Annotations["annotation1"]).To(Equal("value"))
		Expect(node.Spec.Taints).To(HaveLen(1))
		Expect(node.Spec.Taints[0].Key).To(Equal("taint1"))

		By("updating existing labels, annotations, and taints")
		cluster = getCluster(0, 1, 2)
		cluster.Nodes[0].Labels = map[string]string{"label1": "updated"}
		cluster.Nodes[0].Annotations = map[string]string{
			"annotation1": "updated",
			"annotation2": "2",
		}
		cluster.Nodes[0].Taints = []corev1.Taint{
			{
				Key:    "taint2",
				Value:  "2",
				Effect: corev1.TaintEffectNoExecute,
			},
			{
				Key:    "taint1",
				Value:  "updated",
				Effect: corev1.TaintEffectNoExecute,
			},
		}
		cluster.TaintCP = true
		clusterSetAndWait(cluster)

		By("testing control plane taints")
		for _, n := range []string{node1, node2, node3} {
			out, stderr, err := kubectl("get", "-o=json", "node", n)
			Expect(err).ShouldNot(HaveOccurred(), "stdout: %s, stderr: %s", out, stderr)
			var node corev1.Node
			err = json.Unmarshal(out, &node)
			Expect(err).ShouldNot(HaveOccurred(), "stdout: %s", out)
			Expect(node.Spec.Taints).Should(ContainElement(corev1.Taint{
				Key:    "cke.cybozu.com/master",
				Effect: corev1.TaintEffectPreferNoSchedule,
			}))
		}
		for _, n := range []string{node4, node5} {
			out, stderr, err := kubectl("get", "-o=json", "node", n)
			Expect(err).ShouldNot(HaveOccurred(), "stdout: %s, stderr: %s", out, stderr)
			var node corev1.Node
			err = json.Unmarshal(out, &node)
			Expect(err).ShouldNot(HaveOccurred(), "stdout: %s", out)
			Expect(node.Spec.Taints).ShouldNot(ContainElement(corev1.Taint{
				Key:    "cke.cybozu.com/master",
				Effect: corev1.TaintEffectPreferNoSchedule,
			}))
		}

		By("adding hostname")
		cluster = getCluster(0, 1, 2)
		cluster.Nodes[0].Hostname = "node1"
		clusterSetAndWait(cluster)

		Eventually(func() error {
			status, _, err := getClusterStatus(cluster)
			if err != nil {
				return err
			}

			var targetNode *corev1.Node
			for _, n := range status.Kubernetes.Nodes {
				if n.Name == "node1" {
					targetNode = &n
					break
				}
			}
			if targetNode == nil {
				return errors.New("node1 was not found")
			}

			nodeReady := false
			for _, cond := range targetNode.Status.Conditions {
				if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
					nodeReady = true
					break
				}
			}
			if !nodeReady {
				return errors.New("node1 is not ready")
			}
			return nil
		}).Should(Succeed())

		By("clearing CNI configuration file directory")
		_, _, err = execAt(node1, "test", "-f", dummyCNIConf)
		Expect(err).Should(HaveOccurred())
	})

	It("removes all taints", func() {
		_, _, _ = kubectl("taint", "--all=true", "node", "coil.cybozu.com/bootstrap-")
		_, _, _ = kubectl("taint", "--all=true", "node", "taint1-")
		_, _, _ = kubectl("taint", "--all=true", "node", "taint2-")
	})

	It("should recognize nodes that have recovered", func() {
		By("removing a worker node")
		cluster := getCluster(0, 1, 2)
		// remove node4
		cluster.Nodes = append(cluster.Nodes[:3], cluster.Nodes[4:]...)
		clusterSetAndWait(cluster)

		By("recovering the cluster")
		cluster = getCluster(0, 1, 2)
		clusterSetAndWait(cluster)

		stdout, stderr, err := kubectl("get", "nodes", "-o=json")
		Expect(err).ShouldNot(HaveOccurred(), "stdout: %s, stderr: %s", stdout, stderr)

		By("confirming that the removed node rejoined the cluster: " + node4)
		var nodes corev1.NodeList
		err = json.Unmarshal(stdout, &nodes)
		Expect(err).ShouldNot(HaveOccurred())

		var isFound bool
		for _, n := range nodes.Items {
			if node4 == n.Name {
				isFound = true
				break
			}
		}
		Expect(isFound).To(BeTrue())
	})

	It("should exclude updateOp of the shutdowned node", func() {
		By("Terminating a control plane")
		Expect(stopCKE()).To(Succeed())
		_, _, err := execAt(node2, "sudo", "systemd-run", "halt", "-f", "-f")
		Expect(err).NotTo(HaveOccurred())
		Eventually(func() error {
			_, err := execAtLocal("ping", "-c", "1", "-W", "1", node2)
			return err
		}).ShouldNot(Succeed())
		Expect(runCKE(ckeImageURL)).To(Succeed())
		waitServerStatusCompletion()

		By("Recovering the cluster by promoting a worker")
		cluster := getCluster(0, 2, 3)
		clusterSetAndWait(cluster)
	})
}
