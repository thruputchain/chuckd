package dogwoodutil

import (
	"encoding/hex"
	"runtime"
	"testing"

	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

func vid(b byte) proto.ValidatorID {
	var id proto.ValidatorID
	id[0] = b
	return id
}

// assertTreesEqual recursively checks two trees have identical structure and
// node IDs.
func assertTreesEqual(t *testing.T, want, got *Tree) {
	t.Helper()
	if want == nil && got == nil {
		return
	}
	if want == nil || got == nil {
		t.Fatalf("nil mismatch: want=%v got=%v", want, got)
	}
	if want.Node != got.Node {
		t.Fatalf("node mismatch: want %x got %x", want.Node, got.Node)
	}
	if len(want.Children) != len(got.Children) {
		t.Fatalf("children len mismatch at %x: want %d got %d",
			want.Node, len(want.Children), len(got.Children))
	}
	for i := range want.Children {
		assertTreesEqual(t, want.Children[i], got.Children[i])
	}
}

// The example in dogwood.x: the tree whose root A has the children B and C,
// where B has the child D, is [(A, 2), (B, 1), (D, 0), (C, 0)].
func TestEncode_IsPreOrder(t *testing.T) {
	a, b, c, d := vid('A'), vid('B'), vid('C'), vid('D')
	root := &Tree{
		Node: a,
		Children: []*Tree{
			{Node: b, Children: []*Tree{{Node: d}}},
			{Node: c},
		},
	}
	want := proto.DogwoodTree{
		{Node: a, Num_children: 2},
		{Node: b, Num_children: 1},
		{Node: d, Num_children: 0},
		{Node: c, Num_children: 0},
	}
	got := root.Encode()
	if len(got) != len(want) {
		t.Fatalf("want %d nodes, got %d", len(want), len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("node %d: want (%x, %d), got (%x, %d)",
				i, want[i].Node[0], want[i].Num_children, got[i].Node[0], got[i].Num_children)
		}
	}
}

func TestDecodeTree_RoundTrip(t *testing.T) {
	spine := &Tree{Node: vid(0)}
	for i := 1; i < 200; i++ {
		var id proto.ValidatorID
		id[0], id[1] = byte(i), byte(i>>8)
		spine = &Tree{Node: id, Children: []*Tree{spine}}
	}

	trees := map[string]*Tree{
		"single": {Node: vid(1)},
		"multilevel": {
			Node: vid(1),
			Children: []*Tree{
				{Node: vid(2), Children: []*Tree{{Node: vid(5)}, {Node: vid(6)}}},
				{Node: vid(3)},
				{Node: vid(4), Children: []*Tree{{Node: vid(7)}}},
			},
		},
		"wide": {
			Node: vid(1),
			Children: []*Tree{
				{Node: vid(10)}, {Node: vid(20)}, {Node: vid(30)}, {Node: vid(40)}, {Node: vid(50)},
			},
		},
		"deep spine": spine,
	}
	for name, root := range trees {
		got, err := DecodeTree(root.Encode())
		if err != nil {
			t.Fatalf("%s: DecodeTree: %v", name, err)
		}
		assertTreesEqual(t, root, got)
	}
}

func TestDecodeTree_Rejects(t *testing.T) {
	cases := map[string]proto.DogwoodTree{
		"nil":   nil,
		"empty": {},
		"missing last child": {
			{Node: vid(1), Num_children: 2},
			{Node: vid(2)},
		},
		"missing grandchild": {
			{Node: vid(1), Num_children: 2},
			{Node: vid(2), Num_children: 1},
			{Node: vid(3)},
		},
		"node after the root's subtree": {
			{Node: vid(1), Num_children: 1},
			{Node: vid(2)},
			{Node: vid(3)},
		},
		"node after a leaf root": {
			{Node: vid(1)},
			{Node: vid(2)},
		},
		"more children than nodes": {
			{Node: vid(1), Num_children: ^proto.DogwoodInt32(0)},
			{Node: vid(2)},
		},
		"more children than the nodes not owed": {
			{Node: vid(1), Num_children: 2},
			{Node: vid(2), Num_children: 1},
			{Node: vid(3)},
		},
		"validator twice": {
			{Node: vid(1), Num_children: 2},
			{Node: vid(2)},
			{Node: vid(1)},
		},
		"validator under itself": {
			{Node: vid(1), Num_children: 1},
			{Node: vid(1)},
		},
	}
	for name, nodes := range cases {
		if _, err := DecodeTree(nodes); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
}

// Descending counts (n-1, n-2, ..., 0) pass a check of each count against the
// nodes after it, but would reserve n²/2 child places before the tree turned
// out not to close. DecodeTree must reject them having reserved no more than
// the input's length.
func TestDecodeTree_DescendingCountsAllocateLinearly(t *testing.T) {
	const n = 10_000
	nodes := make(proto.DogwoodTree, n)
	for i := range nodes {
		nodes[i].Node[0], nodes[i].Node[1] = byte(i), byte(i>>8)
		nodes[i].Num_children = proto.DogwoodInt32(n - 1 - i)
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := DecodeTree(nodes)
	runtime.ReadMemStats(&after)

	if err == nil {
		t.Fatal("decoded descending counts")
	}
	// n²/2 pointers would be about 400 MB; the input is 360 KB.
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 16<<20 {
		t.Fatalf("allocated %d bytes rejecting %d nodes", allocated, n)
	}
}

// A route's hash is the SHA-256 hash of its pre-order nodes' XDR encoding:
// the count, then each validator ID and its number of children. The
// coordinator's proto::dag tests check the same vector.
func TestHash_Vector(t *testing.T) {
	m := libxdr.NewXdrMarshaler()
	root := &Tree{Node: vid(1), Children: []*Tree{{Node: vid(2)}}}
	nodes := root.Encode()

	wantXdr := "00000002" + // two nodes
		"0100000000000000000000000000000000000000000000000000000000000000" + "00000001" +
		"0200000000000000000000000000000000000000000000000000000000000000" + "00000000"
	bb := m.MarshalXdr(proto.XDR_DogwoodTree(&nodes))
	if got := hex.EncodeToString(bb.Bytes()); got != wantXdr {
		t.Fatalf("encoding:\nwant %s\ngot  %s", wantXdr, got)
	}
	bb.Recycle()

	const wantHash = "7025ccc1f9c99551982c4000863a7ef26f711c6c86737af0facb371e54d73a18"
	h := Hash(m, nodes)
	if got := hex.EncodeToString(h[:]); got != wantHash {
		t.Fatalf("hash: want %s, got %s", wantHash, got)
	}
	if TreeHash(m, root) != h {
		t.Fatal("TreeHash disagrees with Hash of the encoding")
	}
}

func TestFindChildren(t *testing.T) {
	root := &Tree{
		Node: vid(1),
		Children: []*Tree{
			{Node: vid(2), Children: []*Tree{{Node: vid(4)}, {Node: vid(5)}}},
			{Node: vid(3)},
		},
	}
	for _, tc := range []struct {
		v    proto.ValidatorID
		want []proto.ValidatorID
	}{
		{vid(1), []proto.ValidatorID{vid(2), vid(3)}},
		{vid(2), []proto.ValidatorID{vid(4), vid(5)}},
		{vid(3), []proto.ValidatorID{}},
	} {
		got, ok := root.FindChildren(tc.v)
		if !ok {
			t.Fatalf("%x: not found", tc.v[0])
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%x: want %d children, got %d", tc.v[0], len(tc.want), len(got))
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%x: child %d: want %x, got %x", tc.v[0], i, tc.want[i][0], got[i][0])
			}
		}
	}
	if _, ok := root.FindChildren(vid(9)); ok {
		t.Fatal("found a validator not in the tree")
	}
}
