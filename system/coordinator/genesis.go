package coordinator

import (
	"context"
	"fmt"
	"slices"

	"github.com/thruputchain/chuckd/util/protoutil"
	"github.com/thruputchain/chuckd/util/xdrutil"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

type BlockScheduler interface {
	Schedulercoord_propose_block(context.Context, proto.BlockID, proto.ProposalContext, proto.ProposalBatch) (proto.SchedulerProposalResult, error)
	Schedulercoord_commit_block(context.Context, proto.BlockID, proto.ConsensusValue) (proto.SchedulerCommitOutcome, error)
}

// ProposeGenesis executes the supplied transactions on the configuration block.
// The caller can check the resulting value against its manifest before commit.
func ProposeGenesis(ctx context.Context, scheduler BlockScheduler, parent *proto.DbTip, txs []proto.SignedTransaction) (proto.BlockID, *proto.ConsensusValue, error) {
	batch := xdrutil.ParallelizeSignedTransactionBatch(libxdr.NewXdrMarshaler(), 1, txs)
	result, err := scheduler.Schedulercoord_propose_block(ctx, parent.Id, proto.ProposalContext{}, &batch)
	if err != nil {
		return 0, nil, fmt.Errorf("proposing genesis: %w", err)
	}
	if result.Outcome != proto.SchedulerProposalOK {
		return 0, nil, fmt.Errorf("proposing genesis: %v", result.Outcome)
	}
	block := result.Proposed_block()
	header := &block.Proposal.Header
	if header.Block_height != 1 || header.Network_hash != parent.Value.Proposal_header.Network_hash || header.Proposer != (proto.ValidatorID{}) || header.Block_timepoint != 0 {
		return 0, nil, fmt.Errorf("genesis proposal disagrees with configuration or context")
	}
	proposed := &block.Proposal.Transactions
	if !protoutil.IsSaneProposalTxs(proposed) {
		return 0, nil, fmt.Errorf("malformed genesis proposal transactions")
	}
	hashes, err := xdrutil.SerializeSignedTransactionHashBatch(proposed.Signed_hash)
	if err != nil || !slices.Equal(hashes, protoutil.HashSignedTxs(txs)) {
		return 0, nil, fmt.Errorf("genesis proposal has different transactions")
	}
	return block.Block_id, protoutil.ProposalValue(&parent.Value, &block.Proposal), nil
}

func CommitBlock(ctx context.Context, scheduler BlockScheduler, id proto.BlockID, value *proto.ConsensusValue) error {
	outcome, err := scheduler.Schedulercoord_commit_block(ctx, id, *value)
	if err != nil {
		return fmt.Errorf("committing block: %w", err)
	}
	if outcome != proto.SchedulerCommitOK {
		return fmt.Errorf("committing block: %v", outcome)
	}
	return nil
}
