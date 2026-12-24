package dogwood

import (
	"context"
	"fmt"
	"slices"

	"github.com/thruputchain/chuckd/net/router"
	"github.com/thruputchain/chuckd/util/dogwoodutil"
	"github.com/thruputchain/chuckd/util/protoutil"
	"github.com/thruputchain/lib-go/liblog"
	"github.com/thruputchain/lib-go/libmem"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

type Multiplex struct {
	router   router.Router
	sender   *TransmissionSender
	receiver *TransmissionReceiver
	nav      *Navigator
	mMsg     libxdr.XdrMarshaler
	mTree    libxdr.XdrMarshaler
}

func NewMultiplex(
	ctx context.Context,
	router router.Router,
	s *TransmissionSender,
	r *TransmissionReceiver,
	n *Navigator,
) *Multiplex {
	return &Multiplex{
		router:   router,
		sender:   s,
		receiver: r,
		nav:      n,
		mMsg:     libxdr.NewXdrMarshaler(),
		mTree:    libxdr.NewXdrMarshaler(),
	}
}

func (x *Multiplex) Start(context.Context) {}

func (x *Multiplex) Receive(ctx context.Context) ([]byte, proto.ValidatorID, error) {
loop:
	for {
		typ, pay, from, err := x.receiver.Receive(ctx)
		if err != nil {
			return nil, proto.ValidatorID{}, err
		}

		switch typ {
		case proto.DogwoodTransmissionPayload:
			liblog.Tracef(ctx, "dogwood multiplex at %v: receiving payload, message size %d", x.selfString(), len(pay))
			return pay, from, nil
		case proto.DogwoodTransmissionRoute:
			x.receiveRouting(ctx, from, pay)
			continue loop
		default: // unknown type
		}
	}
}

func (x *Multiplex) selfString() string {
	return protoutil.VIDString(protoutil.PublicVID(x.router.Self()))
}

func (x *Multiplex) DisseminateRoutes(ctx context.Context, ts []*dogwoodutil.Tree) {
	liblog.Debugf(ctx, "dogwood multiplex at %v: disseminating %d routes", x.selfString(), len(ts))
	rs := make([]proto.DogwoodTree, len(ts))
	for i := range rs {
		rs[i] = ts[i].Encode()
	}
	for routes := range slices.Chunk(rs, proto.KDogwoodMaxRoutes) {
		x.sendRouting(ctx, proto.DogwoodRouting{Routes: routes})
	}
}

func (x *Multiplex) sendRouting(ctx context.Context, routing proto.DogwoodRouting) {
	p := x.mMsg.MarshalXdr(&routing)
	x.sender.Send(ctx, proto.DogwoodTransmissionRoute, p)
}

// receiveRouting caches the routes of a DogwoodRouting from source. A source
// disseminates only trees rooted at itself, so a tree rooted elsewhere is
// dropped.
func (x *Multiplex) receiveRouting(ctx context.Context, source proto.ValidatorID, p []byte) {
	liblog.Tracef(ctx, "dogwood multiplex at %v: receiving routes, message size %d", x.selfString(), len(p))

	routing := proto.DogwoodRouting{}

	err := libxdr.UnmarshalXdr(&routing, p)
	if err != nil {
		liblog.Errorf(ctx, "dogwood multiplex at %v: unmarshalling routing message: %v", x.selfString(), err)
		return
	}

	for _, nodes := range routing.Routes {
		t, err := dogwoodutil.DecodeTree(nodes)
		if err != nil {
			liblog.Errorf(ctx, "dogwood multiplex at %v: encountered invalid routing tree: %v", x.selfString(), err)
			continue
		}
		if !protoutil.ValidatorIDEqual(t.Node, source) {
			liblog.Errorf(ctx, "dogwood multiplex at %v: dropping a route from %v rooted at %v",
				x.selfString(), protoutil.VIDString(source), protoutil.VIDString(t.Node))
			continue
		}
		h := dogwoodutil.Hash(x.mTree, nodes)
		liblog.Tracef(ctx, "dogwood multiplex at %v: caching route %v", x.selfString(), libxdr.HashString(h))
		x.nav.CacheRoute(ctx, t)
	}
}

func (x *Multiplex) Send(ctx context.Context, pay libmem.BorrowedBytes) error {
	if n := pay.Len(); n < 1 || n > proto.KDogwoodMaxPayloadBytes {
		pay.Recycle()
		return fmt.Errorf("dogwood payload of %d bytes, want 1 to %d", n, proto.KDogwoodMaxPayloadBytes)
	}
	x.sender.Send(ctx, proto.DogwoodTransmissionPayload, pay)
	return nil
}
