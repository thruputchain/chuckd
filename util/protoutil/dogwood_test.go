package protoutil

import (
	"bytes"
	"context"
	"encoding/hex"
	"math/rand"
	"testing"

	"github.com/thruputchain/lib-go/librand"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
)

// dogwoodVectorDelivery is the delivery of the known-answer vector below.
func dogwoodVectorDelivery() proto.DogwoodDelivery {
	var source proto.ValidatorID
	for i := range source {
		source[i] = byte(i)
	}
	routeHash := proto.DogwoodTreeHash(bytes.Repeat([]byte{0xaa}, 32))
	return proto.DogwoodDelivery{
		Stream: proto.DogwoodStream{Source_id: source, Stream_id: 7},
		Route:  proto.DogwoodRoute{Route_hash: &routeHash},
		Pkg: proto.DogwoodPackage{
			Transmission: proto.DogwoodTransmission{
				Transmission_id:     9,
				Type:                proto.DogwoodTransmissionPayload,
				Num_payload_bytes:   3,
				Num_payload_sheaves: 1,
				Num_parity_sheaves:  2,
				Max_bytes_per_chunk: 3,
				Shuffle_seed:        5,
			},
			Chunk: proto.DogwoodChunk{Sheaf_index: 1, Chunk_index: 0, Chunk: []byte("abc")},
		},
	}
}

// The known-answer vector, signed with RFC 8032 TEST 1's key. The XDR is
// written out field by field, so the test also pins what gets hashed. The
// message and signature were checked over these XDR bytes against the BLAKE3
// team's Rust blake3 crate and ed25519-zebra, the Ed25519 implementation hogd
// and scpd use.
const (
	dogwoodVectorXdr = "" +
		"000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f" + // stream.source_id
		"0000000000000007" + // stream.stream_id
		"00000001" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + // route.route_hash, present
		"00000000" + // route.route_nodes, absent
		"0000000000000009" + // pkg.transmission.transmission_id
		"00000000" + // pkg.transmission.type: DogwoodTransmissionPayload
		"0000000000000003" + // pkg.transmission.num_payload_bytes
		"00000001" + // pkg.transmission.num_payload_sheaves
		"00000002" + // pkg.transmission.num_parity_sheaves
		"00000003" + // pkg.transmission.max_bytes_per_chunk
		"00000005" + // pkg.transmission.shuffle_seed
		"00000001" + // pkg.chunk.sheaf_index
		"00000000" + // pkg.chunk.chunk_index
		"00000003" + "61626300" // pkg.chunk.chunk: "abc" and one byte of padding
	dogwoodVectorMessage   = "000f446f67776f6f6444656c6976657279" + "c06c4b6c52dfe2793d4f85e746a64d11c3690be043702c88ad61eea5c6e914f0"
	dogwoodVectorSignature = "a24eaabc6fe3d23c2006d541bb2b7bd80ec7330d9d28483b24a193e5ce78f134e5ed30ea1159c8b9893dc93897178c501478d5646008a08544ba5ee7ee851500"
)

func rfc8032Test1SecretKey(t testing.TB) proto.ValidatorSecretKey {
	t.Helper()
	v := rfc8032Vectors[0]
	secretKey := proto.ValidatorSecretKey{Scheme: proto.Ed25519}
	seed, _ := hex.DecodeString(v.seed)
	publicKey, _ := hex.DecodeString(v.publicKey)
	copy(secretKey.Ed25519()[:32], seed)
	copy(secretKey.Ed25519()[32:], publicKey)
	return secretKey
}

func TestDogwoodDeliveryVector(t *testing.T) {
	delivery := dogwoodVectorDelivery()

	bb := libxdr.NewXdrMarshaler().MarshalXdr(&delivery)
	defer bb.Recycle()
	if got := hex.EncodeToString(bb.Bytes()); got != dogwoodVectorXdr {
		t.Fatalf("xdr %s, want %s", got, dogwoodVectorXdr)
	}

	msg := dogwoodDeliveryMessage(&delivery)
	if got := hex.EncodeToString(msg[:]); got != dogwoodVectorMessage {
		t.Errorf("message %s, want %s", got, dogwoodVectorMessage)
	}

	signature := SignDogwoodDelivery(rfc8032Test1SecretKey(t), &delivery)
	if got := hex.EncodeToString(signature.Ed25519()[:]); got != dogwoodVectorSignature {
		t.Errorf("signature %s, want %s", got, dogwoodVectorSignature)
	}
	if !VerifyDogwoodDelivery(ed25519PublicKey(t, rfc8032Vectors[0].publicKey), &delivery, signature) {
		t.Error("rejected the vector's signature")
	}
}

// randomDogwoodDelivery returns a delivery with a chunk of chunkLen random
// bytes and a two-node route.
func randomDogwoodDelivery(rng *rand.Rand, chunkLen int) proto.DogwoodDelivery {
	chunk := make([]byte, chunkLen)
	rng.Read(chunk)
	var a, b proto.ValidatorID
	rng.Read(a[:])
	rng.Read(b[:])
	var child proto.DogwoodTreeHash
	rng.Read(child[:])
	nodes := proto.DogwoodTreeNodes{
		{Node: a, Children: []proto.DogwoodTreeHash{child}},
		{Node: b},
	}
	return proto.DogwoodDelivery{
		Stream: proto.DogwoodStream{Source_id: a, Stream_id: rng.Uint64()},
		Route:  proto.DogwoodRoute{Route_nodes: &nodes},
		Pkg: proto.DogwoodPackage{
			Transmission: proto.DogwoodTransmission{
				Transmission_id:     rng.Uint64(),
				Num_payload_bytes:   uint64(5 * chunkLen),
				Num_payload_sheaves: 5,
				Num_parity_sheaves:  2,
				Max_bytes_per_chunk: uint32(chunkLen),
				Shuffle_seed:        rng.Uint32(),
			},
			Chunk: proto.DogwoodChunk{Sheaf_index: 3, Chunk_index: 1, Chunk: chunk},
		},
	}
}

func TestDogwoodDeliverySignVerify(t *testing.T) {
	ctx := context.Background()
	rng := librand.NewRand()
	priv := MustGenerateIdentity(ctx, rng, "")
	other := MustGenerateIdentity(ctx, rng, "")
	publicKey := priv.Public_info.Public_key

	delivery := randomDogwoodDelivery(rng, 60*1024)
	signature := SignDogwoodDelivery(priv.Secret_key, &delivery)
	if !VerifyDogwoodDelivery(publicKey, &delivery, signature) {
		t.Fatal("rejected a valid signature")
	}
	if VerifyDogwoodDelivery(other.Public_info.Public_key, &delivery, signature) {
		t.Error("accepted the signature under another key")
	}

	// Every part of the delivery is signed.
	tampers := map[string]func(d *proto.DogwoodDelivery){
		"chunk byte":      func(d *proto.DogwoodDelivery) { d.Pkg.Chunk.Chunk[len(d.Pkg.Chunk.Chunk)/2] ^= 1 },
		"chunk length":    func(d *proto.DogwoodDelivery) { d.Pkg.Chunk.Chunk = d.Pkg.Chunk.Chunk[:len(d.Pkg.Chunk.Chunk)-1] },
		"chunk index":     func(d *proto.DogwoodDelivery) { d.Pkg.Chunk.Chunk_index++ },
		"sheaf index":     func(d *proto.DogwoodDelivery) { d.Pkg.Chunk.Sheaf_index++ },
		"transmission id": func(d *proto.DogwoodDelivery) { d.Pkg.Transmission.Transmission_id++ },
		"shuffle seed":    func(d *proto.DogwoodDelivery) { d.Pkg.Transmission.Shuffle_seed++ },
		"stream id":       func(d *proto.DogwoodDelivery) { d.Stream.Stream_id++ },
		"source id":       func(d *proto.DogwoodDelivery) { d.Stream.Source_id[0] ^= 1 },
		"route":           func(d *proto.DogwoodDelivery) { (*d.Route.Route_nodes)[1].Node[0] ^= 1 },
		"route form": func(d *proto.DogwoodDelivery) {
			hash := proto.DogwoodTreeHash{}
			d.Route = proto.DogwoodRoute{Route_hash: &hash}
		},
	}
	for name, tamper := range tampers {
		tampered := delivery
		tampered.Pkg.Chunk.Chunk = bytes.Clone(delivery.Pkg.Chunk.Chunk)
		nodes := proto.DogwoodTreeNodes{(*delivery.Route.Route_nodes)[0], (*delivery.Route.Route_nodes)[1]}
		tampered.Route.Route_nodes = &nodes
		tamper(&tampered)
		if VerifyDogwoodDelivery(publicKey, &tampered, signature) {
			t.Errorf("%s: accepted the signature over a changed delivery", name)
		}
	}
	if !VerifyDogwoodDelivery(publicKey, &delivery, signature) {
		t.Error("tampering with copies changed the original delivery")
	}

	tamperedSignature := signature
	tamperedSignature.Ed25519()[0] ^= 1
	if VerifyDogwoodDelivery(publicKey, &delivery, tamperedSignature) {
		t.Error("accepted a changed signature")
	}
}

// A delivery signature and a signature over the delivery's XDR (SignXdr, what
// dogwood signed before) do not verify as each other.
func TestDogwoodDeliverySignatureIsNotAnXdrSignature(t *testing.T) {
	ctx := context.Background()
	rng := librand.NewRand()
	priv := MustGenerateIdentity(ctx, rng, "")
	publicKey := priv.Public_info.Public_key
	m := libxdr.NewXdrMarshaler()
	delivery := randomDogwoodDelivery(rng, 1024)

	if VerifyDogwoodDelivery(publicKey, &delivery, SignXdr(m, priv.Secret_key, &delivery)) {
		t.Error("VerifyDogwoodDelivery accepted a SignXdr signature")
	}
	if VerifyXdr(m, publicKey, &delivery, SignDogwoodDelivery(priv.Secret_key, &delivery)) {
		t.Error("VerifyXdr accepted a SignDogwoodDelivery signature")
	}
}

func TestVerifyDogwoodDeliveryRejectsOtherSchemes(t *testing.T) {
	ctx := context.Background()
	rng := librand.NewRand()
	priv := MustGenerateIdentity(ctx, rng, "")
	delivery := randomDogwoodDelivery(rng, 1024)
	signature := SignDogwoodDelivery(priv.Secret_key, &delivery)

	if VerifyDogwoodDelivery(proto.ValidatorPublicKey{Scheme: proto.MlDsa65}, &delivery, signature) {
		t.Error("accepted an ML-DSA-65 public key")
	}
	if VerifyDogwoodDelivery(priv.Public_info.Public_key, &delivery, proto.Signature{Scheme: proto.MlDsa65}) {
		t.Error("accepted an ML-DSA-65 signature")
	}
}

// The benchmarks compare signing and verifying a delivery with a 60 KiB
// chunk, the size of a large transmission's chunks, against SignXdr and
// VerifyXdr over the same delivery.
func BenchmarkSignDogwoodDelivery(b *testing.B) {
	ctx := context.Background()
	rng := librand.NewRand()
	priv := MustGenerateIdentity(ctx, rng, "")
	delivery := randomDogwoodDelivery(rng, 60*1024)
	m := libxdr.NewXdrMarshaler()
	b.Run("SignDogwoodDelivery", func(b *testing.B) {
		b.SetBytes(int64(len(delivery.Pkg.Chunk.Chunk)))
		for b.Loop() {
			SignDogwoodDelivery(priv.Secret_key, &delivery)
		}
	})
	b.Run("SignXdr", func(b *testing.B) {
		b.SetBytes(int64(len(delivery.Pkg.Chunk.Chunk)))
		for b.Loop() {
			SignXdr(m, priv.Secret_key, &delivery)
		}
	})
}

func BenchmarkVerifyDogwoodDelivery(b *testing.B) {
	ctx := context.Background()
	rng := librand.NewRand()
	priv := MustGenerateIdentity(ctx, rng, "")
	publicKey := priv.Public_info.Public_key
	delivery := randomDogwoodDelivery(rng, 60*1024)
	m := libxdr.NewXdrMarshaler()
	b.Run("VerifyDogwoodDelivery", func(b *testing.B) {
		signature := SignDogwoodDelivery(priv.Secret_key, &delivery)
		b.SetBytes(int64(len(delivery.Pkg.Chunk.Chunk)))
		for b.Loop() {
			VerifyDogwoodDelivery(publicKey, &delivery, signature)
		}
	})
	b.Run("VerifyXdr", func(b *testing.B) {
		signature := SignXdr(m, priv.Secret_key, &delivery)
		b.SetBytes(int64(len(delivery.Pkg.Chunk.Chunk)))
		for b.Loop() {
			VerifyXdr(m, publicKey, &delivery, signature)
		}
	})
}
