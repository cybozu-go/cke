package mtest

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/cybozu-go/cke"
)

func testCKECLI() {
	It("should be able to re-run vault init", func() {
		execSafeAt(host1, "env", "VAULT_TOKEN=cybozu", "VAULT_ADDR=http://10.0.0.11:8200",
			"/opt/bin/ckecli", "vault", "init")

		By("checking the automatic tidy of the PKI secrets engines")
		for _, ca := range cke.CAKeys {
			stdout := execSafeAt(host1, "env", "VAULT_TOKEN=cybozu", "VAULT_ADDR=http://10.0.0.11:8200",
				"/opt/bin/vault", "read", "-format=json", cke.VaultPKIKey(ca)+"/config/auto-tidy")
			var secret struct {
				Data struct {
					Enabled          bool `json:"enabled"`
					TidyCertStore    bool `json:"tidy_cert_store"`
					TidyRevokedCerts bool `json:"tidy_revoked_certs"`
				} `json:"data"`
			}
			err := json.Unmarshal(stdout, &secret)
			Expect(err).NotTo(HaveOccurred(), "ca=%s, stdout=%s", ca, stdout)
			Expect(secret.Data.Enabled).To(BeTrue(), "ca=%s", ca)
			Expect(secret.Data.TidyCertStore).To(BeTrue(), "ca=%s", ca)
			Expect(secret.Data.TidyRevokedCerts).To(BeTrue(), "ca=%s", ca)
		}
	})

	It("should create etcd users with limited access rights", func() {
		By("creating user and role for etcd")
		userName := "mtest"
		ckecliSafe("etcd", "user-add", userName, "/mtest/")

		By("issuing certificate")
		stdout := ckecliSafe("etcd", "issue", userName)
		var res cke.IssueResponse
		err := json.Unmarshal(stdout, &res)
		Expect(err).NotTo(HaveOccurred())

		By("copying certificate")
		rc := remoteTempFile(res.Cert)
		rk := remoteTempFile(res.Key)
		rca := remoteTempFile(res.CACert)

		By("executing etcdctl")
		stdout, stderr, err := etcdctl(rc, rk, rca, "put", "/mtest/a", "test")
		Expect(err).NotTo(HaveOccurred(), "stdout=%s, stderr=%s", stdout, stderr)
		stdout, stderr, err = etcdctl(rc, rk, rca, "put", "/a", "test")
		Expect(err).To(HaveOccurred(), "stdout=%s, stderr=%s", stdout, stderr)
	})

	It("should be able to take backups locally", func() {
		dir, err := os.MkdirTemp("", "")
		Expect(err).NotTo(HaveOccurred())
		defer func() {
			os.RemoveAll(dir)
		}()

		ckecliSafe("etcd", "local-backup", "--dir="+dir)

		out := execSafeAt(host1, "ls", dir)
		names := strings.Fields(string(out))
		Expect(names).To(HaveLen(1))
		oldest := names[0]
		Expect(oldest).To(HavePrefix("etcd-"))
		out = execSafeAt(host1, "stat", "-c", "%a", dir+"/"+oldest)
		Expect(strings.TrimSpace(string(out))).To(Equal("600"))

		time.Sleep(2 * time.Second)
		ckecliSafe("etcd", "local-backup", "--dir="+dir, "--max-backups=2")
		time.Sleep(2 * time.Second)
		ckecliSafe("etcd", "local-backup", "--dir="+dir, "--max-backups=2")
		out = execSafeAt(host1, "ls", dir)
		names = strings.Fields(string(out))
		Expect(names).To(HaveLen(2))
		Expect(names).NotTo(ContainElement(oldest))
	})

	It("should connect to the CKE managed etcd", func() {
		By("issuing root certificate")
		stdout := ckecliSafe("etcd", "root-issue")
		var res cke.IssueResponse
		err := json.Unmarshal(stdout, &res)
		Expect(err).ShouldNot(HaveOccurred())

		By("copying certificate")
		rc := remoteTempFile(res.Cert)
		rk := remoteTempFile(res.Key)
		rca := remoteTempFile(res.CACert)

		By("executing etcdctl")
		stdout, stderr, err := etcdctl(rc, rk, rca, "endpoint", "health")
		Expect(err).NotTo(HaveOccurred(), "stdout=%s, stderr=%s", stdout, stderr)
	})

	It("should connect to the kube-apiserver", func() {
		By("using admin certificate")
		ckecliSafe("kubernetes", "issue", ">", "/tmp/mtest-kube-config")

		stdout, stderr, err := kubectl("--kubeconfig", "/tmp/mtest-kube-config", "get", "nodes")
		Expect(err).NotTo(HaveOccurred(), "stdout=%s, stderr=%s", stdout, stderr)

		execSafeAt(host1, "rm", "-f", "/tmp/mtest-kube-config")
	})

	It("should ssh to all nodes", func() {
		for _, node := range []string{node1, node2, node3, node4, node5, node6} {
			Eventually(func() error {
				_, _, err := ckecli("ssh", "cybozu@"+node, "/bin/true")
				if err != nil {
					return err
				}
				return nil
			}).Should(Succeed())
		}
	})

	It("should scp to all nodes", func() {
		for _, node := range []string{node1, node2, node3, node4, node5, node6} {
			srcFile := "/tmp/scpData-" + node
			dstFile := srcFile + "-dest"
			execSafeAt(host1, "touch", srcFile)

			Eventually(func() error {
				stdout, _, err := ckecli("scp", srcFile, node+":"+dstFile)
				if err != nil {
					return fmt.Errorf("%v: stdout=%s", err, stdout)
				}
				stdout, _, err = ckecli("scp", node+":"+dstFile, "/tmp/")
				if err != nil {
					return fmt.Errorf("%v: stdout=%s", err, stdout)
				}
				_, _, err = execAt(host1, "test", "-f", dstFile)
				if err != nil {
					return err
				}
				return nil
			}).Should(Succeed())

			execSafeAt(host1, "rm", "-f", srcFile, dstFile)
		}
	})

	It("should invoke sabakan subcommand successfully", func() {
		ckecliSafe("sabakan", "set-url", "http://localhost:10080")
		ckecliSafe("sabakan", "disable")
		ckecliSafe("sabakan", "enable")
		ckecliSafe("sabakan", "get-url")
	})

	It("should invoke etcd auto-defrag subcommand successfully", func() {
		ckecliSafe("etcd", "auto-defrag", "is-enabled")
		ckecliSafe("etcd", "auto-defrag", "disable")
		ckecliSafe("etcd", "auto-defrag", "enable")
	})

	It("should invoke auto-repair subcommand successfully", func() {
		ckecliSafe("auto-repair", "is-enabled")
		ckecliSafe("auto-repair", "disable")
		ckecliSafe("auto-repair", "enable")
		f := remoteTempFile(`{"having":{"states":["UNHEALTHY","UNREACHABLE"]},"notHaving":{"roles":["boot"]}}`)
		ckecliSafe("auto-repair", "set-variables", f)
		ckecliSafe("auto-repair", "get-variables")
	})
}
