package cke

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/cybozu-go/etcdutil"
	"github.com/google/go-cmp/cmp"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/client/v3/concurrency"
)

const (
	etcdClientURL = "http://localhost:12379"
	etcdPeerURL   = "http://localhost:12380"
)

func startEtcd(t *testing.T) {
	t.Helper()

	cmd := exec.Command("./testbin/etcd",
		"--data-dir", t.TempDir(),
		"--initial-cluster", "default="+etcdPeerURL,
		"--listen-peer-urls", etcdPeerURL,
		"--initial-advertise-peer-urls", etcdPeerURL,
		"--listen-client-urls", etcdClientURL,
		"--advertise-client-urls", etcdClientURL)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	// Wait for etcd to be ready.
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := http.Get(etcdClientURL + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("etcd did not become ready")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func newEtcdClient(t *testing.T) *clientv3.Client {
	cfg := etcdutil.NewConfig(t.Name() + "/")
	cfg.Endpoints = []string{etcdClientURL}

	etcd, err := etcdutil.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return etcd
}

func testConfigVersion(t *testing.T) {
	client := newEtcdClient(t)
	defer client.Close()
	storage := Storage{client}

	ctx := context.Background()
	version, err := storage.GetConfigVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if version != "1" {
		t.Errorf("version is not 1: version %s", version)
	}

	s, err := concurrency.NewSession(client)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := concurrency.NewElection(s, KeyLeader)
	err = e.Campaign(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}

	leaderKey := e.Key()
	err = storage.PutConfigVersion(ctx, leaderKey)
	if err != nil {
		t.Fatal(err)
	}
	version, err = storage.GetConfigVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if version != ConfigVersion {
		t.Errorf("version is not %s: version %s", ConfigVersion, version)
	}
}

func testStorageCluster(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	storage := Storage{client}
	ctx := context.Background()

	_, err := storage.GetCluster(ctx)
	if err != ErrNotFound {
		t.Fatal("cluster found.")
	}
	c := &Cluster{
		Name: "my-cluster",
		Nodes: []*Node{
			{
				Address:  "10.0.1.2",
				Hostname: "node1",
				User:     "cybozu",
			},
		},
		DNSServers: []string{
			"8.8.8.8",
			"8.8.4.4",
		},
	}
	err = storage.PutCluster(ctx, c)
	if err != nil {
		t.Fatal(err)
	}

	got, err := storage.GetCluster(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if !cmp.Equal(c, got) {
		t.Fatalf("got invalid cluster: %v", got)
	}
}

func testStorageConstraints(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	storage := Storage{client}
	ctx := context.Background()

	_, err := storage.GetConstraints(ctx)
	if err != ErrNotFound {
		t.Fatal("constraints found.")
	}
	c := &Constraints{
		ControlPlaneCount:  3,
		MinimumWorkersRate: 50,
	}
	err = storage.PutConstraints(ctx, c)
	if err != nil {
		t.Fatal(err)
	}

	got, err := storage.GetConstraints(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if !cmp.Equal(c, got) {
		t.Fatalf("got invalid constraints: %v", got)
	}
}

func checkLeaderKey(ctx context.Context, s Storage, leaderKey string) (bool, error) {
	resp, err := s.Get(ctx, leaderKey, clientv3.WithKeysOnly())
	if err != nil {
		return false, err
	}
	return len(resp.Kvs) > 0, nil
}

func testStorageRecord(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	storage := Storage{client}
	ctx := context.Background()

	rs, err := storage.GetRecords(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 0 {
		t.Fatalf("records found.%d", len(rs))
	}

	s, err := concurrency.NewSession(client)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := concurrency.NewElection(s, KeyLeader)
	err = e.Campaign(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}

	leaderKey := e.Key()

	isLeader, err := checkLeaderKey(ctx, storage, leaderKey)
	if err != nil {
		t.Fatal(err)
	}
	if !isLeader {
		t.Error("failed to confirm leadership")
	}

	r := NewRecord(1, "my-operation-1", []string{})
	err = storage.RegisterRecord(ctx, leaderKey, r)
	if err != nil {
		t.Fatal(err)
	}

	got, err := storage.GetRecords(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatal("record was not registered")
	}

	if !cmp.Equal(r, got[0]) {
		t.Fatalf("got invalid record: %#v, %#v", r, got[0])
	}

	nextID, err := storage.NextRecordID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if nextID != r.ID+1 {
		t.Fatalf("nextID was not incremented: %d", nextID)
	}

	newR := *r
	newR.Complete()
	err = storage.UpdateRecord(ctx, leaderKey, r)
	if err != nil {
		t.Fatal(err)
	}

	got, err = storage.GetRecords(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}

	if !cmp.Equal(r, got[0]) {
		t.Fatalf("got invalid record: %v", got[0])
	}

	for i := int64(2); i <= 400; i++ {
		record := NewRecord(i, fmt.Sprintf("my-operation-%d", i), []string{})
		err = storage.RegisterRecord(ctx, leaderKey, record)
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err = storage.GetRecords(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 {
		t.Error("length mismatch", len(got))
	}

	ch1, err := storage.WatchRecords(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	ch2, err := storage.WatchRecords(ctx, 150)
	if err != nil {
		t.Fatal(err)
	}
	ch3, err := storage.WatchRecords(ctx, 500)
	if err != nil {
		t.Fatal(err)
	}

	for i := int64(401); i <= 600; i++ {
		record := NewRecord(i, fmt.Sprintf("my-operation-%d", i), []string{})
		err = storage.RegisterRecord(ctx, leaderKey, record)
		if err != nil {
			t.Fatal(err)
		}
	}

	expectID := int64(381)
	for result := range ch1 {
		expectOperation := fmt.Sprintf("my-operation-%d", expectID)
		if result.ID != expectID {
			t.Fatalf("drop record: %d", expectID)
		}
		if result.Operation != expectOperation {
			t.Fatalf("invalid record: %v", result)
		}

		if result.ID == 600 {
			break
		}
		expectID++
	}

	expectID = int64(251)
	for result := range ch2 {
		expectOperation := fmt.Sprintf("my-operation-%d", expectID)
		if result.ID != expectID {
			t.Fatalf("drop record: %d", expectID)
		}
		if result.Operation != expectOperation {
			t.Fatalf("invalid record: %v", result)
		}

		if result.ID == 600 {
			break
		}
		expectID++
	}

	expectID = int64(1)
	for result := range ch3 {
		expectOperation := fmt.Sprintf("my-operation-%d", expectID)
		if result.ID != expectID {
			t.Fatalf("drop record: %d", expectID)
		}
		if result.Operation != expectOperation {
			t.Fatalf("invalid record: %v", result)
		}

		if result.ID == 600 {
			break
		}
		expectID++
	}

	record := NewRecord(80, "updated", []string{})
	err = storage.UpdateRecord(ctx, leaderKey, record)
	if err != nil {
		t.Fatal(err)
	}

	result := <-ch1
	if result.ID != 80 {
		t.Fatalf("cannot watch updated record: %v", result)
	}
	if result.Operation != "updated" {
		t.Fatalf("invalid record: %v", result)
	}

	result = <-ch2
	if result.ID != 80 {
		t.Fatalf("cannot watch updated record: %v", result)
	}
	if result.Operation != "updated" {
		t.Fatalf("invalid record: %v", result)
	}

	result = <-ch3
	if result.ID != 80 {
		t.Fatalf("cannot watch updated record: %v", result)
	}
	if result.Operation != "updated" {
		t.Fatalf("invalid record: %v", result)
	}

	err = e.Resign(ctx)
	if err != nil {
		t.Fatal(err)
	}

	isLeader, err = checkLeaderKey(ctx, storage, leaderKey)
	if err != nil {
		t.Fatal(err)
	}
	if isLeader {
		t.Error("failed to confirm loss of leadership")
	}

	err = storage.RegisterRecord(ctx, leaderKey, r)
	if err != ErrNoLeader {
		t.Fatal("leader did not resign")
	}

	err = storage.UpdateRecord(ctx, leaderKey, &newR)
	if err != ErrNoLeader {
		t.Fatal("leader did not resign")
	}
}

func testStorageMaint(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	storage := Storage{client}
	ctx := context.Background()

	s, err := concurrency.NewSession(client)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := concurrency.NewElection(s, KeyLeader)
	err = e.Campaign(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}

	leaderKey := e.Key()
	for i := int64(1); i < 11; i++ {
		r := NewRecord(i, "my-operation", []string{})
		err = storage.RegisterRecord(ctx, leaderKey, r)
		if err != nil {
			t.Fatal(err)
		}
	}

	err = storage.maintRecords(ctx, leaderKey, 100)
	if err != nil {
		t.Fatal(err)
	}

	records, err := storage.GetRecords(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}

	if len(records) != 10 {
		t.Error(`len(records) != 10`)
	}

	err = storage.maintRecords(ctx, leaderKey, 8)
	if err != nil {
		t.Fatal(err)
	}

	records, err = storage.GetRecords(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}

	if len(records) != 8 {
		t.Fatal(`len(records) != 8`)
	}

	if records[7].ID != 3 {
		t.Error(`records[7].ID != 3`)
	}
}

func testStorageResource(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	storage := Storage{client}
	ctx := context.Background()

	keys, err := storage.ListResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 0 {
		t.Error(`len(keys) != 0`)
	}

	_, _, err = storage.GetResource(ctx, "Namespace/foo")
	if err != ErrNotFound {
		t.Error(`err != ErrNotFound,`, err)
	}

	err = storage.SetResource(ctx, "Namespace/foo", "bar")
	if err != nil {
		t.Fatal(err)
	}

	fooVal, _, err := storage.GetResource(ctx, "Namespace/foo")
	if err != nil {
		t.Fatal(err)
	}
	if string(fooVal) != "bar" {
		t.Error(`string(fooVal) != "bar",`, string(fooVal))
	}

	err = storage.SetResource(ctx, "Pod/foo/pod1", "test")
	if err != nil {
		t.Fatal(err)
	}

	keys, err = storage.ListResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expectedKeys := []string{"Namespace/foo", "Pod/foo/pod1"}
	if !cmp.Equal(expectedKeys, keys) {
		t.Error("unexpected list result:", cmp.Diff(expectedKeys, keys))
	}

	err = storage.SetResource(ctx, "ConfigMap/foo/conf1", "test")
	if err != nil {
		t.Fatal(err)
	}

	err = storage.SetResource(ctx, "ServiceAccount/foo/sa1", "test")
	if err != nil {
		t.Fatal(err)
	}

	resources, err := storage.GetAllResources(ctx)
	if err != nil {
		t.Fatal(err)
	}

	expected := []string{"Namespace/foo", "ServiceAccount/foo/sa1", "ConfigMap/foo/conf1", "Pod/foo/pod1"}
	actual := make([]string, len(resources))
	for i, r := range resources {
		actual[i] = r.Key
	}
	if !cmp.Equal(expected, actual) {
		t.Error("unexpected resource list", cmp.Diff(expected, actual))
	}

	err = storage.DeleteResource(ctx, "Namespace/foo")
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = storage.GetResource(ctx, "Namespace/foo")
	if err != ErrNotFound {
		t.Error(`err != ErrNotFound,`, err)
	}
}

func testStorageSabakan(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	s := Storage{client}
	ctx := context.Background()

	_, rev, err := s.GetClusterWithRevision(ctx)
	if err != ErrNotFound {
		t.Error("unexpected error:", err)
	}
	if rev != 0 {
		t.Error("unexpected revision:", rev)
	}

	_, err = s.GetSabakanQueryVariables(ctx)
	if err != ErrNotFound {
		t.Error(`err != ErrNotFound,`, err)
	}

	const vars = `{"having": {"racks": [0, 1, 2]}}`
	err = s.SetSabakanQueryVariables(ctx, vars)
	if err != nil {
		t.Fatal(err)
	}

	vars2, err := s.GetSabakanQueryVariables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(vars2) != vars {
		t.Error("unexpected query variables:", string(vars2))
	}

	err = s.DeleteSabakanQueryVariables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.GetSabakanQueryVariables(ctx)
	if err != ErrNotFound {
		t.Error(`err != ErrNotFound,`, err)
	}
	// deleting unset variables should not fail
	err = s.DeleteSabakanQueryVariables(ctx)
	if err != nil {
		t.Fatal(err)
	}

	_, rev, err = s.GetSabakanTemplate(ctx)
	if err != ErrNotFound {
		t.Error(`err != ErrNotFound,`, err)
	}
	if rev != 0 {
		t.Error(`rev != 0`, rev)
	}

	tmpl := &Cluster{Name: "aaa"}
	err = s.SetSabakanTemplate(ctx, tmpl)
	if err != nil {
		t.Fatal(err)
	}

	tmpl2, rev, err := s.GetSabakanTemplate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rev == 0 {
		t.Error(`rev == 0`)
	}
	if tmpl2.Name != tmpl.Name {
		t.Error(`tmpl2.Name != tmpl.Name`, tmpl2.Name)
	}

	err = s.PutCluster(ctx, tmpl)
	if err != nil {
		t.Fatal(err)
	}
	c, rev2, err := s.GetClusterWithRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c == nil {
		t.Error("c is nil")
	}
	if rev2 != 0 {
		t.Error("unexpected revision:", rev2)
	}

	err = s.PutClusterWithTemplateRevision(ctx, tmpl, rev, KeySabakanTemplate)
	if err != nil {
		t.Fatal(err)
	}
	c, rev2, err = s.GetClusterWithRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c == nil {
		t.Error("c is nil")
	}
	if rev2 != rev {
		t.Error(`rev2 != rev`, rev2, rev)
	}

	_, err = s.GetSabakanURL(ctx)
	if err != ErrNotFound {
		t.Error(`err != ErrNotFound`, err)
	}

	u := "http://localhost:12345"
	err = s.SetSabakanURL(ctx, u)
	if err != nil {
		t.Fatal(err)
	}

	u2, err := s.GetSabakanURL(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u2 != u {
		t.Error(`u2 != u`, u2)
	}

	disabled, err := s.IsSabakanDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("sabakan integration should not be disabled by default")
	}

	err = s.EnableSabakan(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = s.IsSabakanDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !disabled {
		t.Error("sabakan integration could not be disabled")
	}

	err = s.EnableSabakan(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = s.IsSabakanDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("sabakan integration could not be re-enabled")
	}
}

func testStorageAutoRepair(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	s := Storage{client}
	ctx := context.Background()

	_, err := s.GetAutoRepairQueryVariables(ctx)
	if err != ErrNotFound {
		t.Error(`err != ErrNotFound,`, err)
	}

	const vars = `{"having": {"racks": [0, 1, 2]}}`
	err = s.SetAutoRepairQueryVariables(ctx, vars)
	if err != nil {
		t.Fatal(err)
	}

	vars2, err := s.GetAutoRepairQueryVariables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(vars2) != vars {
		t.Error("unexpected query variables:", string(vars2))
	}

	err = s.DeleteAutoRepairQueryVariables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.GetAutoRepairQueryVariables(ctx)
	if err != ErrNotFound {
		t.Error(`err != ErrNotFound,`, err)
	}
	// deleting unset variables should not fail
	err = s.DeleteAutoRepairQueryVariables(ctx)
	if err != nil {
		t.Fatal(err)
	}

	disabled, err := s.IsAutoRepairDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("sabakan-triggered automatic repair should not be disabled by default")
	}

	err = s.EnableAutoRepair(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = s.IsAutoRepairDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !disabled {
		t.Error("sabakan-triggered automatic repair could not be disabled")
	}

	err = s.EnableAutoRepair(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = s.IsAutoRepairDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("sabakan-triggered automatic repair could not be re-enabled")
	}
}

func testStorageReboot(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	storage := Storage{client}
	ctx := context.Background()

	s, err := concurrency.NewSession(client)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := concurrency.NewElection(s, KeyLeader)
	err = e.Campaign(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}

	leaderKey := e.Key()

	// initial state = there are no entries && rq is enabled

	// index 0 does not exist
	_, err = storage.GetRebootsEntry(ctx, 0)
	if err != ErrNotFound {
		t.Error("unexpected error:", err)
	}

	// get all - no entries
	ents, err := storage.GetRebootsEntries(ctx)
	if err != nil {
		t.Fatal("GetRebootsEntries failed:", err)
	}
	if len(ents) != 0 {
		t.Error("Unknown entries:", ents)
	}

	// index 0 does not exist
	err = storage.DeleteRebootsEntry(ctx, leaderKey, 0)
	if err != nil {
		t.Fatal("DeleteRebootsEntry failed:", err)
	}

	// first write - index is 0
	node := "1.2.3.4"
	entry := NewRebootQueueEntry(node)
	err = storage.RegisterRebootsEntry(ctx, entry)
	if err != nil {
		t.Fatal("RegisterRebootsEntry failed:", err)
	}

	// second write - index is 1
	node2 := "12.34.56.78"
	entry2 := NewRebootQueueEntry(node2)
	err = storage.RegisterRebootsEntry(ctx, entry2)
	if err != nil {
		t.Fatal("RegisterRebootsEntry failed:", err)
	}

	// get index 1 - the second written entry is return
	ent, err := storage.GetRebootsEntry(ctx, 1)
	if err != nil {
		t.Fatal("GetRebootsEntry failed:", err)
	}
	if !cmp.Equal(ent, entry2) {
		t.Error("GetRebootsEntry returned unexpected result:", cmp.Diff(ent, entry2))
	}

	// get all - entries are returned in written order
	entries := []*RebootQueueEntry{entry, entry2}
	ents, err = storage.GetRebootsEntries(ctx)
	if err != nil {
		t.Fatal("GetRebootsEntries failed:", err)
	}
	if !cmp.Equal(ents, entries) {
		t.Error("GetRebootsEntries returned unexpected result:", cmp.Diff(ents, entries))
	}

	// update index 0 and get index 0 - updated entry is returned
	entry.Status = RebootStatusRebooting
	err = storage.UpdateRebootsEntry(ctx, entry)
	if err != nil {
		t.Fatal("UpdateRebootsEntry failed:", err)
	}
	ent, err = storage.GetRebootsEntry(ctx, 0)
	if err != nil {
		t.Fatal("GetRebootsEntry failed:", err)
	}
	if !cmp.Equal(ent, entry) {
		t.Error("GetRebootsEntry returned unexpected result:", cmp.Diff(ent, entry))
	}

	// delete index 0 - the entry will not be got nor updated
	err = storage.DeleteRebootsEntry(ctx, leaderKey, 0)
	if err != nil {
		t.Fatal("DeleteRebootsEntry failed:", err)
	}
	_, err = storage.GetRebootsEntry(ctx, 0)
	if err != ErrNotFound {
		t.Error("unexpected error:", err)
	}
	err = storage.UpdateRebootsEntry(ctx, entry)
	if err == nil {
		t.Error("UpdateRebootsEntry succeeded for deleted entry")
	}

	// rq is enabled by default
	disabled, err := storage.IsRebootQueueDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("reboot queue should be enabled by default")
	}

	// disable rq and get its state
	err = storage.EnableRebootQueue(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = storage.IsRebootQueueDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !disabled {
		t.Error("reboot queue could not be disabled")
	}

	// re-enable rq and get its state
	err = storage.EnableRebootQueue(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = storage.IsRebootQueueDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("reboot queue could not be re-enabled")
	}

	// rq is not running by default
	running, err := storage.IsRebootQueueRunning(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if running {
		t.Error("reboot queue should not be running by default")
	}

	// report running rq and get its state
	err = storage.SetRebootQueueRunning(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	running, err = storage.IsRebootQueueRunning(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !running {
		t.Error("reboot queue could not be reported running")
	}

	// report not running rq and get its state
	err = storage.SetRebootQueueRunning(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	running, err = storage.IsRebootQueueRunning(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if running {
		t.Error("reboot queue could not be reported not running")
	}
}

func testStorageRepair(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	storage := Storage{client}
	ctx := context.Background()

	s, err := concurrency.NewSession(client)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := concurrency.NewElection(s, KeyLeader)
	err = e.Campaign(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}

	leaderKey := e.Key()

	// initial state = there are no entries && repair-queue is enabled

	// index 0 does not exist
	_, err = storage.GetRepairsEntry(ctx, 0)
	if err != ErrNotFound {
		t.Error("unexpected error:", err)
	}

	// get all - no entries
	ents, err := storage.GetRepairsEntries(ctx)
	if err != nil {
		t.Fatal("GetRepairsEntries failed:", err)
	}
	if len(ents) != 0 {
		t.Error("Unknown entries:", ents)
	}

	// index 0 does not exist
	err = storage.DeleteRepairsEntry(ctx, leaderKey, 0)
	if err != nil {
		t.Fatal("DeleteRepairsEntry failed:", err)
	}

	// first write - index is 0
	entry := NewRepairQueueEntry("operation1", "machine1", "1.2.3.4", "")
	err = storage.RegisterRepairsEntry(ctx, entry)
	if err != nil {
		t.Fatal("RegisterRepairsEntry failed:", err)
	}

	// second write - index is 1
	entry2 := NewRepairQueueEntry("operation2", "machine2", "12.34.56.78", "")
	err = storage.RegisterRepairsEntry(ctx, entry2)
	if err != nil {
		t.Fatal("RegisterRepairsEntry failed:", err)
	}

	// get index 1 - the second written entry is return
	ent, err := storage.GetRepairsEntry(ctx, 1)
	if err != nil {
		t.Fatal("GetRepairsEntry failed:", err)
	}
	if !cmp.Equal(ent, entry2) {
		t.Error("GetRepairsEntry returned unexpected result:", cmp.Diff(ent, entry2))
	}

	// get all - entries are returned in written order
	entries := []*RepairQueueEntry{entry, entry2}
	ents, err = storage.GetRepairsEntries(ctx)
	if err != nil {
		t.Fatal("GetRepairsEntries failed:", err)
	}
	if !cmp.Equal(ents, entries) {
		t.Error("GetRepairsEntries returned unexpected result:", cmp.Diff(ents, entries))
	}

	// update index 0 and get index 0 - updated entry is returned
	entry.Status = RepairStatusProcessing
	err = storage.UpdateRepairsEntry(ctx, entry)
	if err != nil {
		t.Fatal("UpdateRepairsEntry failed:", err)
	}
	ent, err = storage.GetRepairsEntry(ctx, 0)
	if err != nil {
		t.Fatal("GetRepairsEntry failed:", err)
	}
	if !cmp.Equal(ent, entry) {
		t.Error("GetRepairsEntry returned unexpected result:", cmp.Diff(ent, entry))
	}

	// delete index 0 - the entry will not be got nor updated
	err = storage.DeleteRepairsEntry(ctx, leaderKey, 0)
	if err != nil {
		t.Fatal("DeleteRepairsEntry failed:", err)
	}
	_, err = storage.GetRepairsEntry(ctx, 0)
	if err != ErrNotFound {
		t.Error("unexpected error:", err)
	}
	err = storage.UpdateRepairsEntry(ctx, entry)
	if err == nil {
		t.Error("UpdateRepairsEntry succeeded for deleted entry")
	}

	// repair-queue is enabled by default
	disabled, err := storage.IsRepairQueueDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("repair queue should not be disabled by default")
	}

	// disable repair-queue and get its state
	err = storage.EnableRepairQueue(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = storage.IsRepairQueueDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !disabled {
		t.Error("repair queue could not be disabled")
	}

	// re-enable repair-queue and get its state
	err = storage.EnableRepairQueue(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = storage.IsRepairQueueDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("repair queue could not be re-enabled")
	}
}

func testStatus(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	s := Storage{client}
	ctx := context.Background()

	_, err := s.GetStatus(ctx)
	if err != ErrNotFound {
		t.Error("unexpected error:", err)
	}

	resp, err := client.Grant(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}

	err = s.SetStatus(ctx, resp.ID, &ServerStatus{Phase: PhaseCompleted, Timestamp: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}

	status, err := s.GetStatus(ctx)
	if err != nil {
		t.Fatal("unexpected error:", err)
	}
	if status.Phase != PhaseCompleted {
		t.Error("wrong phase:", status.Phase)
	}

	_, err = client.Revoke(ctx, resp.ID)
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.GetStatus(ctx)
	if err != ErrNotFound {
		t.Error("err is not ErrNotFound. err=", err)
	}
}

func testStorageAutoDefrag(t *testing.T) {
	t.Parallel()

	client := newEtcdClient(t)
	defer client.Close()
	s := Storage{client}
	ctx := context.Background()

	disabled, err := s.IsAutoDefragDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("automatic defragmentation should not be disabled by default")
	}

	err = s.EnableAutoDefrag(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = s.IsAutoDefragDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !disabled {
		t.Error("automatic defragmentation could not be disabled")
	}

	err = s.EnableAutoDefrag(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err = s.IsAutoDefragDisabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if disabled {
		t.Error("automatic defragmentation could not be re-enabled")
	}
}

func TestStorage(t *testing.T) {
	startEtcd(t)

	t.Run("ConfigVersion", testConfigVersion)
	t.Run("Cluster", testStorageCluster)
	t.Run("Constraints", testStorageConstraints)
	t.Run("Record", testStorageRecord)
	t.Run("Maint", testStorageMaint)
	t.Run("Resource", testStorageResource)
	t.Run("Sabakan", testStorageSabakan)
	t.Run("AutoRepair", testStorageAutoRepair)
	t.Run("AutoDefrag", testStorageAutoDefrag)
	t.Run("Reboot", testStorageReboot)
	t.Run("Repair", testStorageRepair)
	t.Run("Status", testStatus)
}
