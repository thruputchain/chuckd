package coordinator

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/thruputchain/chuckd/util/protoutil"
	"github.com/thruputchain/chuckd/util/xdrutil"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

type BlockScheduler interface {
	Schedulercoord_submit_vetted(context.Context, proto.ValidatorID, proto.ParallelSignedTransactionBatch) error
	Schedulercoord_validate_block(context.Context, proto.BlockID, proto.SchedulerValidationInput) (proto.SchedulerValidationResult, error)
	Schedulercoord_discard_block(context.Context, proto.BlockID) error
	Schedulercoord_commit_block(context.Context, proto.BlockID, proto.ConsensusValue) (proto.SchedulerCommitOutcome, error)
}

// ExecuteGenesis executes the supplied transactions on the configuration block.
// The caller can check the resulting value against its manifest before commit.
func ExecuteGenesis(ctx context.Context, scheduler BlockScheduler, parent *proto.DbTip, txs []proto.SignedTransaction) (proto.BlockID, *proto.ConsensusValue, error) {
	m := libxdr.NewXdrMarshaler()
	hashes := protoutil.HashSignedTxs(txs)
	// The genesis commitment uses one segment per nonempty batch and an
	// empty replay record per transaction.
	input := proto.SchedulerValidationInput{
		Network_hash: parent.Value.Proposal_header.Network_hash,
		Block_height: 1,
		Transactions: proto.ProposalTxs{
			Signed_hash:           xdrutil.ParallelizeSignedTransactionHashBatch(m, 1, hashes),
			Nondeterministic_data: xdrutil.ParallelizeNondeterministicProposalDataBatch(m, 1, make([]proto.NondeterministicProposalData, len(txs))),
		},
	}
	if err := scheduler.Schedulercoord_submit_vetted(ctx, input.Context.Proposer, xdrutil.ParallelizeSignedTransactionBatch(m, 1, txs)); err != nil {
		return 0, nil, fmt.Errorf("submitting genesis transactions: %w", err)
	}
	result, err := scheduler.Schedulercoord_validate_block(ctx, parent.Id, input)
	if err != nil {
		return 0, nil, fmt.Errorf("executing genesis: %w", err)
	}
	if result.Outcome != proto.SchedulerValidationOK {
		return 0, nil, fmt.Errorf("executing genesis: %v", result.Outcome)
	}
	block := result.Block()
	header := &block.Header
	actual, err := xdrutil.SerializeSignedTransactionBatch(block.Signed_transactions)
	if header.Block_height != input.Block_height || header.Network_hash != input.Network_hash || header.Proposer != input.Context.Proposer || header.Block_timepoint != input.Context.Block_timepoint {
		err = fmt.Errorf("genesis disagrees with configuration or context")
	} else if err == nil && !slices.Equal(hashes, protoutil.HashSignedTxs(actual)) {
		err = fmt.Errorf("genesis executed different transactions")
	}
	if err != nil {
		return 0, nil, errors.Join(err, scheduler.Schedulercoord_discard_block(ctx, block.Block_id))
	}
	proposal := proto.Proposal{Header: block.Header, Transactions: input.Transactions}
	return block.Block_id, protoutil.ProposalValue(&parent.Value, &proposal), nil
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
