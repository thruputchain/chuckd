package protoutil

import (
	"sync"

	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
	"lukechampine.com/blake3"
)

// dogwoodDeliveryDomainSeparator is cxs(DomainSeparator("DogwoodDelivery")),
// which starts the message a delivery's signature signs: the zero
// ExtensionPoint, the length of the name, and the name.
const dogwoodDeliveryDomainSeparator = "\x00\x0fDogwoodDelivery"

// dogwoodDeliveryMessageLen is 49 bytes: the domain separator and a 32-byte
// BLAKE3 digest.
const dogwoodDeliveryMessageLen = len(dogwoodDeliveryDomainSeparator) + 32

// A blake3.Hasher holds a 16 KiB input buffer, too large to allocate per
// delivery.
var dogwoodHasherPool = sync.Pool{
	New: func() any { return blake3.New(32, nil) },
}

// dogwoodDeliveryMessage returns the message that a delivery's signature
// signs:
//
//	cxs(DomainSeparator("DogwoodDelivery")) || BLAKE3-256(xdr(delivery))
//
// A delivery carries a chunk of up to tens of kilobytes, and plain Ed25519
// passes over the message it signs twice with SHA-512, once for the nonce and
// once for the challenge (verification passes over it once). Signing the
// 49-byte message instead passes over the chunk once, with BLAKE3, which is
// several times faster than SHA-512; Ed25519 then hashes only 49 bytes.
//
// The domain separator keeps a delivery signature from being taken for a
// signature over another object. And since 49 is not a multiple of 4, the
// message is never the XDR encoding of anything: the validator key's other
// signatures, which are over XDR encodings (SignXdr), never verify as
// delivery signatures, and delivery signatures never verify as theirs.
func dogwoodDeliveryMessage(delivery *proto.DogwoodDelivery) [dogwoodDeliveryMessageLen]byte {
	h := dogwoodHasherPool.Get().(*blake3.Hasher)
	defer dogwoodHasherPool.Put(h)
	h.Reset()
	libxdr.MarshalXdrWriter(h, delivery)

	var msg [dogwoodDeliveryMessageLen]byte
	n := copy(msg[:], dogwoodDeliveryDomainSeparator)
	h.Sum(msg[:n]) // msg[:n] has room for the digest, so Sum fills msg in place
	return msg
}

// SignDogwoodDelivery signs delivery for a DogwoodDeliveryEnvelope with plain
// Ed25519 over dogwoodDeliveryMessage(delivery).
func SignDogwoodDelivery(secretKey proto.ValidatorSecretKey, delivery *proto.DogwoodDelivery) proto.Signature {
	msg := dogwoodDeliveryMessage(delivery)
	return SignBytes(secretKey, msg[:])
}

// VerifyDogwoodDelivery verifies a signature that SignDogwoodDelivery made,
// under the ZIP-215 rules VerifyBytes applies. It reports false for a key or
// signature in a scheme other than Ed25519.
func VerifyDogwoodDelivery(pubKey proto.ValidatorPublicKey, delivery *proto.DogwoodDelivery, sig proto.Signature) bool {
	if pubKey.Scheme != proto.Ed25519 || sig.Scheme != proto.Ed25519 {
		return false
	}
	msg := dogwoodDeliveryMessage(delivery)
	sigBytes := *sig.Ed25519()
	return VerifyBytes(pubKey, msg[:], sigBytes[:])
}
