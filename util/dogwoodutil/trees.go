package dogwoodutil

import (
	"fmt"

	"github.com/thruputchain/chuckd/util/protoutil"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

// Tree is a dogwood route tree: a validator, and the subtrees of its
// children, in order.
type Tree struct {
	Node     proto.ValidatorID
	Children []*Tree
}

// Encode returns t's nodes in pre-order, each with the number of its
// children: the wire form of a route (proto.DogwoodTree).
func (t *Tree) Encode() proto.DogwoodTree {
	var nodes proto.DogwoodTree
	stack := []*Tree{t}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		nodes = append(nodes, proto.DogwoodTreeNode{
			Node:         n.Node,
			Num_children: proto.DogwoodInt32(len(n.Children)),
		})
		// Pushed last to first, so that the first child comes off next.
		for i := len(n.Children) - 1; i >= 0; i-- {
			stack = append(stack, n.Children[i])
		}
	}
	return nodes
}

// DecodeTree reads the tree whose nodes, in pre-order, are nodes. It fails
// unless the root's subtree ends exactly at the end of nodes, and unless every
// validator in it is distinct.
func DecodeTree(nodes proto.DogwoodTree) (*Tree, error) {
	if len(nodes) == 0 {
		return nil, fmt.Errorf("empty route tree")
	}

	// A node whose children are still to come, and how many of them are.
	type open struct {
		tree    *Tree
		pending proto.DogwoodInt32
	}

	var root *Tree
	var stack []open
	// How many nodes the open nodes' children still need: the sum of their
	// pending counts.
	owed := 0
	seen := make(map[proto.ValidatorID]struct{}, len(nodes))

	for i, node := range nodes {
		if i > 0 && len(stack) == 0 {
			return nil, fmt.Errorf("route tree has %d nodes after its root's subtree", len(nodes)-i)
		}
		if _, ok := seen[node.Node]; ok {
			return nil, fmt.Errorf("route tree names validator %x twice", node.Node)
		}
		seen[node.Node] = struct{}{}

		// This node fills one of the owed places, and its own children must
		// fit in the nodes after it alongside the places still owed. So every
		// child place reserved below is a node of the input, and all of them
		// together come to fewer than len(nodes): a count checked only against
		// the nodes after it would let descending counts (n-1, n-2, ..., 0)
		// reserve n²/2 places.
		if i > 0 {
			owed--
		}
		if rest := len(nodes) - i - 1; uint64(owed)+uint64(node.Num_children) > uint64(rest) {
			return nil, fmt.Errorf("route tree node %d has %d children, but of the %d nodes after it, %d are owed to earlier nodes",
				i, node.Num_children, rest, owed)
		}
		owed += int(node.Num_children)

		t := &Tree{Node: node.Node, Children: make([]*Tree, 0, node.Num_children)}
		if len(stack) == 0 {
			root = t
		} else {
			parent := &stack[len(stack)-1]
			parent.tree.Children = append(parent.tree.Children, t)
			parent.pending--
			if parent.pending == 0 {
				stack = stack[:len(stack)-1]
			}
		}
		if node.Num_children > 0 {
			stack = append(stack, open{tree: t, pending: node.Num_children})
		}
	}

	if len(stack) > 0 {
		return nil, fmt.Errorf("route tree ends before node %x has all its children", stack[len(stack)-1].tree.Node)
	}
	return root, nil
}

// Hash returns the route hash of the tree whose nodes, in pre-order, are
// nodes: the SHA-256 hash of their XDR encoding.
func Hash(m libxdr.XdrMarshaler, nodes proto.DogwoodTree) proto.DogwoodTreeHash {
	return libxdr.HashXdr(m, proto.XDR_DogwoodTree(&nodes))
}

// TreeHash returns t's route hash.
func TreeHash(m libxdr.XdrMarshaler, t *Tree) proto.DogwoodTreeHash {
	return Hash(m, t.Encode())
}

func (t *Tree) FindChildren(v proto.ValidatorID) ([]proto.ValidatorID, bool) {

	if protoutil.ValidatorIDEqual(v, t.Node) {
		children := make([]proto.ValidatorID, len(t.Children))
		for i := range t.Children {
			children[i] = t.Children[i].Node
		}
		return children, true
	}

	for _, ch := range t.Children {
		x, ok := ch.FindChildren(v)
		if ok {
			return x, true
		}
	}

	return nil, false
}
