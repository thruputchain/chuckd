package dogwood

import (
	"context"
	"sync"
	"time"

	"github.com/thruputchain/chuckd/net/discovery"
	"github.com/thruputchain/chuckd/util/dogwoodutil"
	"github.com/thruputchain/chuckd/util/protoutil"
	"github.com/thruputchain/lib-go/libflow"
	"github.com/thruputchain/lib-go/liblog"
	"github.com/thruputchain/lib-go/libmem"
	"github.com/thruputchain/lib-go/libtime"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

// StreamProcessor takes the packages of deliveries, after their source and
// signature check out. A package is one chunk of a transmission of the given
// type: its delivery's route type.
type StreamProcessor interface {
	VerifyPackage(proto.ValidatorID, *proto.DogwoodPackage) error
	OnReceive(proto.ValidatorID, proto.DogwoodTransmissionType, *proto.DogwoodPackage)
}

type StreamReceiver struct {
	time libtime.Time
	proc StreamProcessor
	// params
	idleTTL time.Duration
	// systems
	discovery discovery.Discovery
	nav       *Navigator
	caller    Caller
	// performance
	m              libxdr.XdrMarshaler
	receiveWorkers libflow.SubmitWorkerPool
	// state
}

func NewStreamReceiver(
	ctx context.Context,
	time libtime.Time,
	discovery discovery.Discovery,
	nav *Navigator,
	caller Caller,
	numWorkers int,
) *StreamReceiver {

	return &StreamReceiver{
		time:           time,
		discovery:      discovery,
		nav:            nav,
		caller:         caller,
		m:              libxdr.NewXdrMarshaler(),
		receiveWorkers: libflow.NewSubmitWorkerPool(ctx, numWorkers),
	}
}

func (r *StreamReceiver) SetProcessor(proc StreamProcessor) {
	r.proc = proc
}

func (r *StreamReceiver) Start(ctx context.Context) {}

func (r *StreamReceiver) Deliver(ctx context.Context, env proto.DogwoodDeliveryEnvelope) {
	r.receiveWorkers.Submit(func() { r.process(ctx, env) })
}

func (r *StreamReceiver) process(ctx context.Context, env proto.DogwoodDeliveryEnvelope) {

	source := env.Delivery.Source_id

	// Before anything else: the source is a validator we know, and it signed
	// the delivery.
	v, ok := r.discovery.LookupValidator(source)
	if !ok {
		liblog.Infof(ctx, "dropping delivery from unknown source %v", protoutil.VIDString(source))
		return
	}
	if !protoutil.VerifyDogwoodDelivery(v.Public_key, &env.Delivery, env.Signature) {
		liblog.Infof(ctx, "dropping delivery: unsupported public key scheme or invalid signature")
		return
	}

	//XXX(DoS): slash the source?
	if err := r.proc.VerifyPackage(source, &env.Delivery.Pkg); err != nil {
		liblog.Errorf(ctx, "dropping delivery due to invalid package: %v", err)
		return
	}

	// recover route; a delivery whose route is faulty or unknown is still
	// received, but not forwarded
	var route NavRoute

	switch env.Delivery.Route.Type {
	case proto.DogwoodTransmissionRoute:
		nodes := *env.Delivery.Route.Route_tree()
		t, err := dogwoodutil.DecodeTree(nodes)
		if err != nil {
			liblog.Errorf(ctx, "received delivery with faulty route: %v", err)
			break
		}
		if !protoutil.ValidatorIDEqual(t.Node, source) {
			liblog.Errorf(ctx, "received delivery from %v with a route rooted at %v",
				protoutil.VIDString(source), protoutil.VIDString(t.Node))
			break
		}
		downstream, ok := t.FindChildren(r.discovery.SelfID())
		if !ok {
			break
		}
		route = NavRoute{Hash: dogwoodutil.Hash(r.m, nodes), Downstream: downstream}
	case proto.DogwoodTransmissionPayload:
		route, _ = r.nav.LookupRoute(ctx, source, *env.Delivery.Route.Route_hash())
	}

	r.proc.OnReceive(source, env.Delivery.Route.Type, &env.Delivery.Pkg)

	var wg sync.WaitGroup
	wg.Add(len(route.Downstream))

	for _, d := range route.Downstream {
		err := r.caller.DogwoodDeliver(ctx, d, libmem.BorrowOnWaitGroup(&wg, env))
		if err != nil {
			liblog.Infof(ctx, "forwarding delivery: %v", err)
		}
	}

	// wg.Wait()
}

// stats

type StreamReceiverStats struct {
	libflow.WorkerPoolStats
}

func (s *StreamReceiver) Stats() StreamReceiverStats {
	return StreamReceiverStats{
		WorkerPoolStats: s.receiveWorkers.Stats(),
	}
}
