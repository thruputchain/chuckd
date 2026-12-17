package dogwood

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/thruputchain/chuckd/net/discovery"
	"github.com/thruputchain/chuckd/net/router"
	"github.com/thruputchain/chuckd/runtime"
	"github.com/thruputchain/chuckd/util/dogwoodutil"
	"github.com/thruputchain/chuckd/util/protoutil"
	"github.com/thruputchain/lib-go/libmem"
	"github.com/thruputchain/lib-go/libtime"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

type receivedPackage struct {
	from proto.ValidatorID
	typ  proto.DogwoodTransmissionType
}

// recordingProcessor records the packages a StreamReceiver hands on.
type recordingProcessor struct {
	lk       sync.Mutex
	received []receivedPackage
}

func (p *recordingProcessor) VerifyPackage(proto.ValidatorID, *proto.DogwoodPackage) error {
	return nil
}

func (p *recordingProcessor) OnReceive(from proto.ValidatorID, typ proto.DogwoodTransmissionType, _ *proto.DogwoodPackage) {
	p.lk.Lock()
	defer p.lk.Unlock()
	p.received = append(p.received, receivedPackage{from: from, typ: typ})
}

func (p *recordingProcessor) get() []receivedPackage {
	p.lk.Lock()
	defer p.lk.Unlock()
	return slices.Clone(p.received)
}

// recordingCaller records whom a StreamReceiver forwards deliveries to.
type recordingCaller struct {
	lk sync.Mutex
	to []proto.ValidatorID
}

func (c *recordingCaller) Start(context.Context) {}

func (c *recordingCaller) DogwoodDeliver(_ context.Context, to proto.ValidatorID, env libmem.BorrowedValue[proto.DogwoodDeliveryEnvelope]) error {
	c.lk.Lock()
	c.to = append(c.to, to)
	c.lk.Unlock()
	env.Recycle()
	return nil
}

func (c *recordingCaller) Stats() CallerStats { return CallerStats{} }

func (c *recordingCaller) get() []proto.ValidatorID {
	c.lk.Lock()
	defer c.lk.Unlock()
	return slices.Clone(c.to)
}

// receiverFixture is a StreamReceiver at validator 1. Validators 0 and 3 send
// it deliveries, and validator 2 is its child on the routes below.
type receiverFixture struct {
	vs     []*proto.ValidatorPrivateInfo
	nav    *Navigator
	recv   *StreamReceiver
	proc   *recordingProcessor
	caller *recordingCaller
}

func newReceiverFixture(t *testing.T) *receiverFixture {
	ctx := t.Context()
	rng := runtime.NewRandFromRoot()
	f := &receiverFixture{
		vs:     make([]*proto.ValidatorPrivateInfo, 4),
		proc:   &recordingProcessor{},
		caller: &recordingCaller{},
	}
	for i := range f.vs {
		f.vs[i] = protoutil.MustGenerateIdentity(ctx, rng, "")
	}
	f.nav = NewNavigator(ctx, libtime.RealTime{}, rng, router.NewTestRouter(f.vs[1].Public_info, nil), time.Minute, time.Second, 1)
	f.recv = NewStreamReceiver(ctx, libtime.RealTime{}, discovery.NewTestDiscovery(ctx, f.vs, 1), f.nav, f.caller, 1)
	f.recv.SetProcessor(f.proc)
	return f
}

func (f *receiverFixture) vid(i int) proto.ValidatorID {
	return protoutil.PublicVID(f.vs[i].Public_info)
}

// tree is the route root -> 1 -> 2.
func (f *receiverFixture) tree(root proto.ValidatorID) proto.DogwoodTree {
	return proto.DogwoodTree{
		{Node: root, Num_children: 1},
		{Node: f.vid(1), Num_children: 1},
		{Node: f.vid(2)},
	}
}

func carriedRoute(nodes proto.DogwoodTree) proto.DogwoodRoute {
	route := proto.DogwoodRoute{Type: proto.DogwoodTransmissionRoute}
	*route.Route_tree() = nodes
	return route
}

func namedRoute(nodes proto.DogwoodTree) proto.DogwoodRoute {
	route := proto.DogwoodRoute{Type: proto.DogwoodTransmissionPayload}
	*route.Route_hash() = dogwoodutil.Hash(libxdr.NewXdrMarshaler(), nodes)
	return route
}

// envelope is a delivery from source along route, signed by signer.
func envelope(signer *proto.ValidatorPrivateInfo, source proto.ValidatorID, route proto.DogwoodRoute) proto.DogwoodDeliveryEnvelope {
	delivery := proto.DogwoodDelivery{
		Source_id: source,
		Route:     route,
		Pkg: proto.DogwoodPackage{
			Transmission: proto.DogwoodTransmission{
				Transmission_id:     1,
				Num_payload_bytes:   3,
				Num_payload_sheaves: 1,
				Num_parity_sheaves:  2,
				Max_bytes_per_chunk: 34e3,
			},
			Chunk: proto.DogwoodChunk{Chunk: []byte("abc")},
		},
	}
	return proto.DogwoodDeliveryEnvelope{
		Signature: protoutil.SignDogwoodDelivery(signer.Secret_key, &delivery),
		Delivery:  delivery,
	}
}

func TestStreamReceiverForwardsAlongItsSourcesCarriedRoute(t *testing.T) {
	f := newReceiverFixture(t)

	f.recv.process(t.Context(), envelope(f.vs[0], f.vid(0), carriedRoute(f.tree(f.vid(0)))))

	if got, want := f.proc.get(), []receivedPackage{{f.vid(0), proto.DogwoodTransmissionRoute}}; !slices.Equal(got, want) {
		t.Errorf("received %v, want %v", got, want)
	}
	if got, want := f.caller.get(), []proto.ValidatorID{f.vid(2)}; !slices.Equal(got, want) {
		t.Errorf("forwarded to %v, want %v", got, want)
	}
}

func TestStreamReceiverDropsADeliveryFromAnUnknownSource(t *testing.T) {
	f := newReceiverFixture(t)
	stranger := protoutil.MustGenerateIdentity(t.Context(), runtime.NewRandFromRoot(), "")
	strangerID := protoutil.PublicVID(stranger.Public_info)

	f.recv.process(t.Context(), envelope(stranger, strangerID, carriedRoute(f.tree(strangerID))))

	if got := f.proc.get(); len(got) != 0 {
		t.Errorf("received %v from a validator outside discovery", got)
	}
	if got := f.caller.get(); len(got) != 0 {
		t.Errorf("forwarded to %v a delivery from a validator outside discovery", got)
	}
}

func TestStreamReceiverDropsADeliveryItsSourceDidNotSign(t *testing.T) {
	f := newReceiverFixture(t)

	f.recv.process(t.Context(), envelope(f.vs[3], f.vid(0), carriedRoute(f.tree(f.vid(0)))))

	if got := f.proc.get(); len(got) != 0 {
		t.Errorf("received %v under another validator's signature", got)
	}
	if got := f.caller.get(); len(got) != 0 {
		t.Errorf("forwarded to %v a delivery under another validator's signature", got)
	}
}

// A route's root is the source of the delivery that carries it. The chunk is
// still received, as for any delivery with a faulty route, but not forwarded.
func TestStreamReceiverDoesNotForwardAlongACarriedRouteRootedElsewhere(t *testing.T) {
	f := newReceiverFixture(t)

	f.recv.process(t.Context(), envelope(f.vs[0], f.vid(0), carriedRoute(f.tree(f.vid(3)))))

	if got, want := f.proc.get(), []receivedPackage{{f.vid(0), proto.DogwoodTransmissionRoute}}; !slices.Equal(got, want) {
		t.Errorf("received %v, want %v", got, want)
	}
	if got := f.caller.get(); len(got) != 0 {
		t.Errorf("forwarded to %v along a route rooted at another validator", got)
	}
}

// A payload names a route its own source disseminated: validator 3 cannot
// send along validator 0's route.
func TestStreamReceiverForwardsAPayloadOnlyAlongItsSourcesRoute(t *testing.T) {
	f := newReceiverFixture(t)
	nodes := f.tree(f.vid(0))
	tree, err := dogwoodutil.DecodeTree(nodes)
	if err != nil {
		t.Fatal(err)
	}
	f.nav.CacheRoute(t.Context(), tree)

	f.recv.process(t.Context(), envelope(f.vs[0], f.vid(0), namedRoute(nodes)))
	f.recv.process(t.Context(), envelope(f.vs[3], f.vid(3), namedRoute(nodes)))

	wantReceived := []receivedPackage{
		{f.vid(0), proto.DogwoodTransmissionPayload},
		{f.vid(3), proto.DogwoodTransmissionPayload},
	}
	if got := f.proc.get(); !slices.Equal(got, wantReceived) {
		t.Errorf("received %v, want %v", got, wantReceived)
	}
	if got, want := f.caller.get(), []proto.ValidatorID{f.vid(2)}; !slices.Equal(got, want) {
		t.Errorf("forwarded to %v, want %v", got, want)
	}
}

// A DogwoodRouting from a source holds trees rooted at that source; the
// multiplexer caches only those.
func TestMultiplexCachesOnlyRoutesRootedAtTheirSource(t *testing.T) {
	f := newReceiverFixture(t)
	mplex := NewMultiplex(t.Context(), router.NewTestRouter(f.vs[1].Public_info, nil), nil, nil, f.nav)
	own, other := f.tree(f.vid(0)), f.tree(f.vid(3))
	m := libxdr.NewXdrMarshaler()
	routing := m.MarshalXdr(&proto.DogwoodRouting{Routes: []proto.DogwoodTree{own, other}})
	defer routing.Recycle()

	mplex.receiveRouting(t.Context(), f.vid(0), routing.Bytes())

	if _, err := f.nav.LookupRoute(t.Context(), f.vid(0), dogwoodutil.Hash(m, own)); err != nil {
		t.Errorf("source's own route: %v", err)
	}
	if _, err := f.nav.LookupRoute(t.Context(), f.vid(3), dogwoodutil.Hash(m, other)); err == nil {
		t.Error("cached a route that validator 0 disseminated but validator 3 roots")
	}
}

// The type of a transmission is its deliveries' route type, so every chunk of
// one transmission comes along the same kind of route.
func TestTransmissionReceiverRejectsAChunkOfAnotherType(t *testing.T) {
	f := newReceiverFixture(t)
	x := NewTransmissionReceiver(t.Context(), proto.DogwoodConfig{Transmission_receiver_decode_worker_count: 1},
		libtime.RealTime{}, f.nav, f.recv)
	header := envelope(f.vs[0], f.vid(0), carriedRoute(f.tree(f.vid(0)))).Delivery.Pkg.Transmission
	key := transmissionKey{ValidatorID: f.vid(0), DogwoodTransmissionID: header.Transmission_id}

	if _, err := x.getPartial(key, proto.DogwoodTransmissionPayload, header); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	if _, err := x.getPartial(key, proto.DogwoodTransmissionRoute, header); err == nil {
		t.Error("accepted a route chunk of a payload transmission")
	}
	if _, err := x.getPartial(key, proto.DogwoodTransmissionPayload, header); err != nil {
		t.Errorf("another payload chunk: %v", err)
	}
}

// sizedBytes claims n bytes without holding them.
type sizedBytes struct {
	n        int
	recycled bool
}

func (b *sizedBytes) Bytes() []byte { return nil }
func (b *sizedBytes) Len() int      { return b.n }
func (b *sizedBytes) Recycle()      { b.recycled = true }

func TestMultiplexSendRefusesPayloadsOutOfBounds(t *testing.T) {
	f := newReceiverFixture(t)
	mplex := NewMultiplex(t.Context(), router.NewTestRouter(f.vs[1].Public_info, nil), nil, nil, f.nav)

	for _, n := range []int{0, proto.KDogwoodMaxPayloadBytes + 1} {
		pay := &sizedBytes{n: n}
		if err := mplex.Send(t.Context(), pay); err == nil {
			t.Errorf("sent a payload of %d bytes", n)
		}
		if !pay.recycled {
			t.Errorf("did not recycle the refused payload of %d bytes", n)
		}
	}
}
