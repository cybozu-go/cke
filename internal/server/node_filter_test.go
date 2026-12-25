package server

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/cybozu-go/cke"
)

func TestEtcdFragmentedMembers(t *testing.T) {
	fragmented := cke.EtcdMemberStatus{DBSize: 6 << 30, DBSizeInUse: 3 << 30, DBSizeQuota: 8 << 30}
	fragmentedLeader := fragmented
	fragmentedLeader.IsLeader = true

	testCases := []struct {
		name     string
		statuses map[string]cke.EtcdMemberStatus
		removed  []string
		expected []string
	}{
		{
			name:     "NoStatus",
			statuses: nil,
			expected: nil,
		},
		{
			name: "NotFragmented",
			statuses: map[string]cke.EtcdMemberStatus{
				"10.0.0.11": {DBSize: 5 << 30, DBSizeInUse: 1 << 30, DBSizeQuota: 8 << 30},
				"10.0.0.12": {DBSize: 7 << 30, DBSizeInUse: 6 << 30, DBSizeQuota: 8 << 30, IsLeader: true},
				"10.0.0.13": {DBSize: 6 << 30, DBSizeInUse: 3 << 30},
			},
			expected: nil,
		},
		{
			name: "Thresholds",
			statuses: map[string]cke.EtcdMemberStatus{
				"10.0.0.11": {DBSize: 700 << 20, DBSizeInUse: 500 << 20, DBSizeQuota: 1000 << 20},
				"10.0.0.12": {DBSize: 700 << 20, DBSizeInUse: 500<<20 + 1, DBSizeQuota: 1000 << 20},
				"10.0.0.13": {DBSize: 700<<20 - 1, DBSizeInUse: 400 << 20, DBSizeQuota: 1000 << 20},
			},
			expected: []string{"10.0.0.11"},
		},
		{
			name: "LeaderLast",
			statuses: map[string]cke.EtcdMemberStatus{
				"10.0.0.11": fragmentedLeader,
				"10.0.0.12": fragmented,
				"10.0.0.13": fragmented,
			},
			expected: []string{"10.0.0.12", "10.0.0.13", "10.0.0.11"},
		},
		{
			name: "TooFewMembers",
			statuses: map[string]cke.EtcdMemberStatus{
				"10.0.0.11": fragmented,
				"10.0.0.12": fragmented,
			},
			removed:  []string{"10.0.0.13"},
			expected: nil,
		},
		{
			name: "NonControlPlane",
			statuses: map[string]cke.EtcdMemberStatus{
				"10.0.0.14": fragmented,
			},
			expected: nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			d := newData().withAllServices()
			d.Status.Etcd.MemberStatuses = tc.statuses
			for _, name := range tc.removed {
				delete(d.Status.Etcd.Members, name)
				delete(d.Status.Etcd.InSyncMembers, name)
			}
			nf := NewNodeFilter(d.Cluster, d.Status)

			var actual []string
			for _, n := range nf.EtcdFragmentedMembers() {
				actual = append(actual, n.Address)
			}
			if diff := cmp.Diff(tc.expected, actual); diff != "" {
				t.Error(diff)
			}
		})
	}
}
