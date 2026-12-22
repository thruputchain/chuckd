package coordinator_loadgen

import (
	"context"
	"strings"
	"testing"

	"github.com/thruputchain/chuckd/util/protoutil"
	"github.com/thruputchain/chuckd/util/xdrutil"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

type fakeGenesisCeremonyControl struct {
	tips       []proto.SchedulerGetTipResult
	loadResult proto.DbSchedResult
	loads      []proto.GenesisConfiguration
	commit     proto.SchedulerCommitOutcome
	batch      proto.ProposalBatch
	parent     proto.BlockID
	committed  *proto.ConsensusValue
	proposed   proto.BlockID
}

func (f *fakeGenesisCeremonyControl) GetTip(context.Context) (proto.SchedulerGetTipResult, error) {
	if len(f.tips) == 0 {
		return proto.SchedulerGetTipResult{}, nil
	}
	tip := f.tips[0]
	f.tips = f.tips[1:]
	return tip, nil
}

func (f *fakeGenesisCeremonyControl) LoadGenesisConfiguration(_ context.Context, genesis proto.GenesisConfiguration) (proto.DbSchedResult, error) {
	f.loads = append(f.loads, genesis)
	return f.loadResult, nil
}

func (f *fakeGenesisCeremonyControl) Schedulercoord_propose_block(_ context.Context, parent proto.BlockID, _ proto.ProposalContext, batch proto.ProposalBatch) (proto.SchedulerProposalResult, error) {
	f.parent, f.batch = parent, batch
	result := proto.SchedulerProposalResult{Outcome: proto.SchedulerProposalOK}
	block := result.Proposed_block()
	block.Block_id = 12
	block.Proposal.Header.Block_height = 1
	m := libxdr.NewXdrMarshaler()
	block.Proposal.Transactions.Signed_hash = xdrutil.ParallelizeSignedTransactionHashBatch(m, 1, protoutil.HashSignedTxs([]proto.SignedTransaction{{}}))
	block.Proposal.Transactions.Nondeterministic_data = xdrutil.ParallelizeNondeterministicProposalDataBatch(m, 1, []proto.NondeterministicProposalData{{}})
	return result, nil
}

func (f *fakeGenesisCeremonyControl) Schedulercoord_commit_block(_ context.Context, id proto.BlockID, value proto.ConsensusValue) (proto.SchedulerCommitOutcome, error) {
	f.proposed, f.committed = id, &value
	return f.commit, nil
}

func loadgenTip(height proto.BlockHeight) proto.SchedulerGetTipResult {
	result := proto.SchedulerGetTipResult{Outcome: proto.SchedulerGetTipOK}
	*result.Db_tip() = proto.DbTip{}
	result.Db_tip().Value.Proposal_header.Block_height = height
	return result
}

func TestEnsureGenesisCeremonyLoadsAndCommitsBeforeInitialization(t *testing.T) {
	parent := loadgenTip(0)
	parent.Db_tip().Id = 7
	ctl := &fakeGenesisCeremonyControl{
		tips: []proto.SchedulerGetTipResult{
			{Outcome: proto.SchedulerGetTipNoGenesisBlock},
			parent,
		},
		loadResult: proto.DbSchedResultOK,
		commit:     proto.SchedulerCommitOK,
	}
	tx := proto.SignedTransaction{}
	initialize, err := ensureGenesisCeremony(
		context.Background(), ctl, proto.GenesisConfiguration{}, []proto.SignedTransaction{tx})
	if err != nil {
		t.Fatal(err)
	}
	if !initialize {
		t.Fatal("new chain should submit post-genesis initialization transactions")
	}
	if len(ctl.loads) != 1 || ctl.batch == nil {
		t.Fatalf("loads=%d request=%v", len(ctl.loads), ctl.batch)
	}
	if ctl.parent != 7 || ctl.proposed != 12 || ctl.committed == nil || ctl.committed.Prev_hash != protoutil.HashValueToProto(&parent.Db_tip().Value) {
		t.Fatal("ceremony request used the wrong parent hash")
	}
	txs, err := xdrutil.SerializeSignedTransactionBatch(*ctl.batch)
	if err != nil {
		t.Fatal(err)
	}
	if len(txs) != 1 || protoutil.HashSignedTx(&txs[0]) != protoutil.HashSignedTx(&tx) {
		t.Fatalf("ceremony request contained %d unexpected transactions", len(txs))
	}
}

func TestEnsureGenesisCeremonyRestoredChainSkipsInitialization(t *testing.T) {
	ctl := &fakeGenesisCeremonyControl{tips: []proto.SchedulerGetTipResult{loadgenTip(7)}}
	initialize, err := ensureGenesisCeremony(
		context.Background(), ctl, proto.GenesisConfiguration{}, []proto.SignedTransaction{{}})
	if err != nil {
		t.Fatal(err)
	}
	if initialize {
		t.Fatal("restored chain should drain generated initialization transactions")
	}
	if len(ctl.loads) != 0 || ctl.batch != nil {
		t.Fatalf("restored chain loaded or recommitted genesis: loads=%d request=%v", len(ctl.loads), ctl.batch)
	}
}

func TestEnsureGenesisCeremonyRejectsFailedCommit(t *testing.T) {
	ctl := &fakeGenesisCeremonyControl{
		tips:   []proto.SchedulerGetTipResult{loadgenTip(0)},
		commit: proto.SchedulerCommitBlockNotFound,
	}
	_, err := ensureGenesisCeremony(
		context.Background(), ctl, proto.GenesisConfiguration{}, []proto.SignedTransaction{{}})
	if err == nil || !strings.Contains(err.Error(), "SchedulerCommitBlockNotFound") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGenesisRejectsDifferentTransactionsBeforeCommit(t *testing.T) {
	ctl := &fakeGenesisCeremonyControl{tips: []proto.SchedulerGetTipResult{loadgenTip(0)}}
	tx := proto.SignedTransaction{}
	tx.Tx.Invocation.Invoked_address[0] = 1
	_, err := ensureGenesisCeremony(context.Background(), ctl, proto.GenesisConfiguration{}, []proto.SignedTransaction{tx})
	if err == nil || !strings.Contains(err.Error(), "different transactions") || ctl.committed != nil {
		t.Fatalf("unexpected result for a replaced genesis transaction: %v, committed %v", err, ctl.committed)
	}
}
