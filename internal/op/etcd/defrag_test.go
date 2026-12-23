package etcd

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
)

const etcdBinary = "../../../testbin/etcd"

// startEtcdCluster starts an etcd cluster of n members and returns their
// client URLs.  Members listen on basePort and the following ports.
func startEtcdCluster(t *testing.T, n, basePort int) []string {
	t.Helper()

	endpoints, _ := startEtcdClusterWithStop(t, n, basePort)
	return endpoints
}

// startEtcdClusterWithStop is startEtcdCluster that also returns a function to
// stop the i-th member.
func startEtcdClusterWithStop(t *testing.T, n, basePort int) ([]string, func(i int)) {
	t.Helper()

	clientURLs := make([]string, n)
	peerURLs := make([]string, n)
	initialCluster := make([]string, n)
	for i := range n {
		clientURLs[i] = fmt.Sprintf("http://localhost:%d", basePort+2*i)
		peerURLs[i] = fmt.Sprintf("http://localhost:%d", basePort+2*i+1)
		initialCluster[i] = fmt.Sprintf("m%d=%s", i, peerURLs[i])
	}

	cmds := make([]*exec.Cmd, n)
	for i := range n {
		cmd := exec.Command(etcdBinary,
			"--name", fmt.Sprintf("m%d", i),
			"--data-dir", t.TempDir(),
			"--initial-cluster", strings.Join(initialCluster, ","),
			"--listen-peer-urls", peerURLs[i],
			"--initial-advertise-peer-urls", peerURLs[i],
			"--listen-client-urls", clientURLs[i],
			"--advertise-client-urls", clientURLs[i])
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds[i] = cmd
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
	}

	// Wait for all members to be ready.
	deadline := time.Now().Add(30 * time.Second)
	for _, u := range clientURLs {
		for {
			resp, err := http.Get(u + "/health")
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatal("etcd did not become ready:", u)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return clientURLs, func(i int) {
		_ = cmds[i].Process.Kill()
		_ = cmds[i].Wait()
	}
}

func newTestClient(t *testing.T, endpoint string) *clientv3.Client {
	t.Helper()

	cli, err := clientv3.New(clientv3.Config{
		Endpoints:   []string{endpoint},
		DialTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Close() })
	return cli
}

// leaderIndex returns the index of the endpoint of the leader.
func leaderIndex(t *testing.T, endpoints []string) int {
	t.Helper()

	for i, ep := range endpoints {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		st, err := newTestClient(t, ep).Status(ctx, ep)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if st.Leader == st.Header.MemberId {
			return i
		}
	}
	t.Fatal("no leader")
	return -1
}

// defragCount returns how many times the member has been defragmented.
func defragCount(t *testing.T, endpoint string) int {
	t.Helper()

	const name = "etcd_disk_backend_defrag_duration_seconds_count"

	resp, err := http.Get(endpoint + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 || fields[0] != name {
			continue
		}
		count, err := strconv.Atoi(fields[1])
		if err != nil {
			t.Fatal(err)
		}
		return count
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatal("metric not found:", name)
	return -1
}

func TestDefragMember(t *testing.T) {
	endpoints := startEtcdCluster(t, 3, 12481)
	ctx := context.Background()

	leader := leaderIndex(t, endpoints)

	// Defragmenting followers does not move the leadership.
	for i, ep := range endpoints {
		if i == leader {
			continue
		}
		if err := defragMember(ctx, newTestClient(t, ep), ep); err != nil {
			t.Fatal(err)
		}
		if count := defragCount(t, ep); count != 1 {
			t.Errorf("follower %s was defragmented %d times", ep, count)
		}
		if l := leaderIndex(t, endpoints); l != leader {
			t.Fatalf("the leadership was moved from %s to %s by defragmenting a follower", endpoints[leader], endpoints[l])
		}
	}
	if count := defragCount(t, endpoints[leader]); count != 0 {
		t.Errorf("the leader was defragmented %d times", count)
	}

	// The leader is defragmented after it resigns.
	ep := endpoints[leader]
	if err := defragMember(ctx, newTestClient(t, ep), ep); err != nil {
		t.Fatal(err)
	}
	if count := defragCount(t, ep); count != 1 {
		t.Errorf("the old leader %s was defragmented %d times", ep, count)
	}
	if l := leaderIndex(t, endpoints); l == leader {
		t.Error("the leadership was not moved before defragmenting the leader")
	}
}

func TestDefragMemberWithoutTransferee(t *testing.T) {
	// The only member is the leader, and there is no member to move the
	// leadership to.
	endpoints := startEtcdCluster(t, 1, 12491)
	ep := endpoints[0]

	err := defragMember(context.Background(), newTestClient(t, ep), ep)
	if err == nil {
		t.Error("defragMember should fail if the leadership cannot be moved")
	}
	if count := defragCount(t, ep); count != 0 {
		t.Errorf("the leader was defragmented %d times", count)
	}
}

func TestCheckAllMembersInSync(t *testing.T) {
	// With 4 members, waitEtcdSyncCommand accepts 3 responsive members, but
	// defragmenting one of them would leave 2, which is less than the quorum.
	endpoints, stop := startEtcdClusterWithStop(t, 4, 12501)
	ctx := context.Background()

	newClient := func(endpoints []string) (*clientv3.Client, error) {
		return clientv3.New(clientv3.Config{
			Endpoints:   endpoints,
			DialTimeout: 5 * time.Second,
		})
	}

	if err := checkAllMembersInSync(ctx, newClient, endpoints); err != nil {
		t.Fatal("all members are running, but:", err)
	}

	// Stop a follower.  Stopping the leader would also fail the check, but
	// with an error of the write that is lost during the leader election.
	down := (leaderIndex(t, endpoints) + 1) % len(endpoints)
	stop(down)

	err := checkAllMembersInSync(ctx, newClient, endpoints)
	if err == nil {
		t.Fatal("checkAllMembersInSync should fail if a member is down")
	}
	if !strings.Contains(err.Error(), endpoints[down]) {
		t.Error("the error should name the member that is down:", err)
	}
}
