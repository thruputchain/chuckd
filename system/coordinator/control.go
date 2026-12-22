package coordinator

import (
	"context"

	"github.com/thruputchain/chuckd/sub/baton/batonkit"
	"github.com/thruputchain/chuckd/sub/sched"
	proto "github.com/thruputchain/thruput-protocol-go"
)

type Control struct {
	system       *System
	conn         sched.SchedulerCoordConn
	genesisReady chan struct{}
}

func (x Control) LoadGenesisConfiguration(ctx context.Context, gb proto.GenesisConfiguration) (proto.DbSchedResult, error) {
	return x.conn.Schedcoord_load_genesis_configuration(ctx, gb)
}

func (x Control) Schedulercoord_submit_vetted(ctx context.Context, vid proto.ValidatorID, batch proto.ParallelSignedTransactionBatch) error {
	return x.conn.Schedulercoord_submit_vetted(ctx, vid, batch)
}

func (x Control) Schedulercoord_validate_block(ctx context.Context, parent proto.BlockID, input proto.SchedulerValidationInput) (proto.SchedulerValidationResult, error) {
	return x.conn.Schedulercoord_validate_block(ctx, parent, input)
}

func (x Control) Schedulercoord_discard_block(ctx context.Context, id proto.BlockID) error {
	return x.conn.Schedulercoord_discard_block(ctx, id)
}

func (x Control) Schedulercoord_commit_block(ctx context.Context, id proto.BlockID, value proto.ConsensusValue) (proto.SchedulerCommitOutcome, error) {
	return x.conn.Schedulercoord_commit_block(ctx, id, value)
}

func (x Control) GetTip(ctx context.Context) (proto.SchedulerGetTipResult, error) {
	return x.conn.Schedcoord_get_tip(ctx)
}

func (x Control) LookupTransactions(ctx context.Context, hashes proto.TransactionHashBatch) (proto.OptSignedTransactionBatch, error) {
	return x.conn.Schedcoord_lookup_transactions(ctx, hashes)
}

func (x Control) SubmitTxs(ctx context.Context, txs []*proto.SignedTransaction) {
	x.system.UnvettedSubmitter.SubmitTxs(ctx, txs...)
}

func (x Control) SubmitParallelTxs(ctx context.Context, txs proto.ParallelSignedTransactionBatch) {
	x.system.UnvettedSubmitter.SubmitParallelTxs(ctx, txs)
}

func (x Control) SignalGenesisIsReady() {
	x.system.signalGenesisIsReady()
}

func (x Control) SetLevers(levers batonkit.BatonLevers) {
	x.system.SetLevers(levers)
}

func (x Control) GetLevers() batonkit.BatonLevers {
	return x.system.GetLevers()
}

func (x Control) SetHooks(hooks batonkit.BatonHooks) {
	x.system.SetHooks(hooks)
}

func (x Control) PauseNominating() {
	x.system.PauseNominating()
}

func (x Control) ResumeNominating() {
	x.system.ResumeNominating()
}
