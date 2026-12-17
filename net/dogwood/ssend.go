package dogwood

import (
	"context"
	"sync"

	"github.com/thruputchain/chuckd/net/discovery"
	"github.com/thruputchain/chuckd/util/dogwoodutil"
	"github.com/thruputchain/chuckd/util/protoutil"
	"github.com/thruputchain/lib-go/libflow"
	"github.com/thruputchain/lib-go/liblog"
	"github.com/thruputchain/lib-go/libmem"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

type StreamSender struct {
	// systems
	discovery discovery.Discovery
	nav       *Navigator
	caller    Caller
	// performance
	m           libxdr.XdrMarshaler
	sendWorkers libflow.SubmitWorkerPool
	// state
	lk      sync.Mutex
	streams map[*SendStream]struct{}
}

// SendStream sends the chunks of one sheaf of a transmission along one route.
type SendStream struct {
	ctx    context.Context
	cancel context.CancelFunc
	parent *StreamSender
	route  proto.DogwoodRoute
	nav    NavRoute
}

func NewStreamSender(
	ctx context.Context,
	discovery discovery.Discovery,
	nav *Navigator,
	caller Caller,
	numWorkers int,
) *StreamSender {

	return &StreamSender{
		discovery:   discovery,
		nav:         nav,
		caller:      caller,
		m:           libxdr.NewXdrMarshaler(),
		sendWorkers: libflow.NewSubmitWorkerPool(ctx, numWorkers),
		streams:     map[*SendStream]struct{}{},
	}
}

func (x *StreamSender) NumStreams() int {
	x.lk.Lock()
	defer x.lk.Unlock()
	return len(x.streams)
}

func (x *StreamSender) Start(context.Context) {}

func (x *StreamSender) DialOptRoute(ctx context.Context, optRoute *dogwoodutil.Tree) (*SendStream, error) {
	if optRoute == nil {
		return x.Dial(ctx)
	} else {
		return x.DialRoute(ctx, optRoute)
	}
}

// DialRoute opens a stream for a DogwoodRouting, which carries the tree t it
// travels along. t's root is this node.
func (x *StreamSender) DialRoute(ctx context.Context, t *dogwoodutil.Tree) (*SendStream, error) {

	nodes := t.Encode()
	downstream, _ := t.FindChildren(x.discovery.SelfID())
	nav := NavRoute{
		Hash:       dogwoodutil.Hash(x.m, nodes),
		Downstream: downstream,
	}

	route := proto.DogwoodRoute{Type: proto.DogwoodTransmissionRoute}
	*route.Route_tree() = nodes

	return x.register(x.newSendStream(ctx, route, nav)), nil
}

// Dial opens a stream for a payload, which travels along one of the routes
// this node disseminated earlier, named by its hash.
func (x *StreamSender) Dial(ctx context.Context) (*SendStream, error) {

	nav, err := x.nav.GetRoute(ctx)
	if err != nil {
		return nil, err
	}

	route := proto.DogwoodRoute{Type: proto.DogwoodTransmissionPayload}
	*route.Route_hash() = nav.Hash

	return x.register(x.newSendStream(ctx, route, nav)), nil
}

func (x *StreamSender) register(ss *SendStream) *SendStream {
	x.lk.Lock()
	defer x.lk.Unlock()
	x.streams[ss] = struct{}{}
	return ss
}

// stream

func (x *StreamSender) newSendStream(
	ctx context.Context,
	route proto.DogwoodRoute,
	nav NavRoute,
) *SendStream {
	ctx, cancel := context.WithCancel(ctx)
	return &SendStream{
		ctx:    ctx,
		cancel: cancel,
		parent: x,
		route:  route,
		nav:    nav,
	}
}

func (x *SendStream) Send(ctx context.Context, pkg libmem.BorrowedValue[*proto.DogwoodPackage]) {

	x.parent.sendWorkers.Submit(
		func() {

			delivery := proto.DogwoodDelivery{
				Source_id: x.parent.discovery.SelfID(),
				Route:     x.route,
				Pkg:       *pkg.Value(),
			}
			env := proto.DogwoodDeliveryEnvelope{
				Signature: protoutil.SignDogwoodDelivery(x.parent.discovery.SecretKey(), &delivery),
				Delivery:  delivery,
			}

			var wg sync.WaitGroup
			wg.Add(len(x.nav.Downstream))

			for _, d := range x.nav.Downstream {
				err := x.parent.caller.DogwoodDeliver(ctx, d, libmem.BorrowOnWaitGroup(&wg, env))
				if err != nil {
					liblog.Infof(ctx, "sending delivery: %v", err)
				}
			}

			go func() {
				wg.Wait()
				pkg.Recycle()
			}()
		},
	)
}

func (x *SendStream) Close() {
	x.cancel()

	x.parent.lk.Lock()
	defer x.parent.lk.Unlock()

	delete(x.parent.streams, x)
}

// stats

type StreamSenderStats struct {
	NumOpenStreams int
	libflow.WorkerPoolStats
}

func (s *StreamSender) Stats() StreamSenderStats {
	s.lk.Lock()
	n := len(s.streams)
	s.lk.Unlock()
	return StreamSenderStats{
		NumOpenStreams:  n,
		WorkerPoolStats: s.sendWorkers.Stats(),
	}
}
