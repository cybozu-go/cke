package etcd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/cybozu-go/cke"
	"github.com/cybozu-go/cke/internal/op"
)

// defragTimeout is the timeout to defragment a member.
// It is far longer than op.TimeoutDuration because defragmentation rewrites
// the whole database.
const defragTimeout = 10 * time.Minute

type etcdDefragOp struct {
	cpNodes []*cke.Node
	target  *cke.Node
	step    int
}

// DefragOp returns an Operator to defragment the database of an etcd member.
//
// The member does not respond during defragmentation, so this should be
// called only when all members are in sync.
func DefragOp(cpNodes []*cke.Node, target *cke.Node) cke.Operator {
	return &etcdDefragOp{
		cpNodes: cpNodes,
		target:  target,
	}
}

func (o *etcdDefragOp) Name() string {
	return "etcd-defrag"
}

func (o *etcdDefragOp) NextCommand() cke.Commander {
	switch o.step {
	case 0:
		o.step++
		return waitAllEtcdMembersCommand{etcdEndpoints(o.cpNodes)}
	case 1:
		o.step++
		return defragCommand{cke.EtcdClientURL(o.target.Address)}
	}
	return nil
}

func (o *etcdDefragOp) Targets() []string {
	return []string{
		o.target.Address,
	}
}

// waitAllEtcdMembersCommand checks that every etcd member is in sync just
// before defragmentation.
//
// This is stricter than waitEtcdSyncCommand, which tolerates unresponsive
// members as long as a majority plus one respond.  The member to be
// defragmented stops responding, so starting with a member already down could
// leave the cluster without a quorum, or without any margin for another
// failure.
type waitAllEtcdMembersCommand struct {
	endpoints []string
}

func (c waitAllEtcdMembersCommand) Run(ctx context.Context, inf cke.Infrastructure, _ string) error {
	return checkAllMembersInSync(ctx, func(endpoints []string) (*clientv3.Client, error) {
		return inf.NewEtcdClient(ctx, endpoints)
	}, c.endpoints)
}

func (c waitAllEtcdMembersCommand) Command() cke.Command {
	return cke.Command{
		Name:   "wait-all-etcd-members",
		Target: strings.Join(c.endpoints, ","),
	}
}

// checkAllMembersInSync returns an error unless the cluster accepts writes and
// every member at the endpoints serves a linearizable read at the latest
// revision.  It does not retry; defragmentation is simply postponed to a later
// run if a member is not ready.
func checkAllMembersInSync(ctx context.Context, newClient func(endpoints []string) (*clientv3.Client, error), endpoints []string) error {
	cli, err := newClient(endpoints)
	if err != nil {
		return err
	}
	defer cli.Close()

	ct, cancel := context.WithTimeout(ctx, op.TimeoutDuration)
	defer cancel()
	resp, err := cli.Grant(ct, 10)
	if err != nil {
		return err
	}
	if resp.ID == clientv3.NoLease {
		return errors.New("no lease")
	}

	for _, ep := range endpoints {
		if err := checkMemberInSync(ctx, newClient, ep, resp.Revision); err != nil {
			return fmt.Errorf("etcd member %s is not in sync: %w", ep, err)
		}
	}
	return nil
}

func checkMemberInSync(ctx context.Context, newClient func(endpoints []string) (*clientv3.Client, error), endpoint string, clusterRev int64) error {
	cli, err := newClient([]string{endpoint})
	if err != nil {
		return err
	}
	defer cli.Close()

	ct, cancel := context.WithTimeout(ctx, op.TimeoutDuration)
	defer cancel()
	resp, err := cli.Get(ct, "health")
	if err != nil {
		return err
	}
	if resp.Header.Revision < clusterRev {
		return fmt.Errorf("revision %d is behind %d", resp.Header.Revision, clusterRev)
	}
	return nil
}

type defragCommand struct {
	endpoint string
}

func (c defragCommand) Run(ctx context.Context, inf cke.Infrastructure, _ string) error {
	cli, err := inf.NewEtcdClient(ctx, []string{c.endpoint})
	if err != nil {
		return err
	}
	defer cli.Close()

	return defragMember(ctx, cli, c.endpoint)
}

// defragMember defragments the member at the endpoint.  cli must be connected
// only to the endpoint.  If the member is the leader, the leadership is moved
// to another member beforehand because the leader would not be able to work
// during defragmentation.
func defragMember(ctx context.Context, cli *clientv3.Client, endpoint string) error {
	// If the member is the leader, move the leadership first and then defragment.
	if err := resignLeader(ctx, cli, endpoint); err != nil {
		return err
	}

	ct, cancel := context.WithTimeout(ctx, defragTimeout)
	defer cancel()
	_, err := cli.Defragment(ct, endpoint)
	return err
}

// resignLeader moves the leadership to another member if the member at the
// endpoint is the leader, so that the member is defragmented after it becomes
// a follower.  This does nothing if the member is not the leader.
func resignLeader(ctx context.Context, cli *clientv3.Client, endpoint string) error {
	ct, cancel := context.WithTimeout(ctx, op.TimeoutDuration)
	defer cancel()

	st, err := cli.Status(ct, endpoint)
	if err != nil {
		return err
	}
	if st.Leader != st.Header.MemberId {
		return nil
	}

	resp, err := cli.MemberList(ct)
	if err != nil {
		return err
	}
	for _, m := range resp.Members {
		if m.ID == st.Leader || m.IsLearner || len(m.Name) == 0 {
			continue
		}
		_, err := cli.MoveLeader(ct, m.ID)
		return err
	}
	return errors.New("no member to move the leadership to")
}

func (c defragCommand) Command() cke.Command {
	return cke.Command{
		Name:   "defrag-etcd",
		Target: c.endpoint,
	}
}
