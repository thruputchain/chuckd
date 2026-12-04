package protoutil

import (
	"context"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/dustin/go-humanize"
	"github.com/thruputchain/lib-go/librand"
	"github.com/thruputchain/lib-go/libstat"
	proto "github.com/thruputchain/thruput-protocol-go"
)

func BenchmarkSign(b *testing.B) {
	ctx := context.Background()
	priv := MustGenerateIdentity(ctx, librand.NewRand(), "")
	msg := make([]byte, 300e3)
	for b.Loop() {
		SignBytes(priv.Secret_key, msg)
	}
}

func TestSign(t *testing.T) {
	ctx := context.Background()
	priv := MustGenerateIdentity(ctx, librand.NewRand(), "")
	msg := make([]byte, 300e3)
	thru := libstat.Counter{}
	for i := 0; i < 10000; i++ {
		SignBytes(priv.Secret_key, msg)
		thru.Add(float64(len(msg)))
	}
	fmt.Printf("signing %v/sec\n", humanize.Bytes(uint64(thru.SpeedPerSec())))
}

func TestSignVerify(t *testing.T) {
	ctx := context.Background()
	priv := MustGenerateIdentity(ctx, librand.NewRand(), "")
	msg := make([]byte, 300e3)
	signature := SignBytes(priv.Secret_key, msg)
	ok := VerifyBytes(priv.Public_info.Public_key, msg, (*signature.Ed25519())[:])
	if !ok {
		t.Errorf("not verifiable")
	}
}

// rfc8032Vectors are RFC 8032 section 7.1, TEST 1-3: seed, public key,
// message, signature. scp_util's sign tests check the same vectors, so chuckd
// and scpd sign and verify the same scheme.
var rfc8032Vectors = []struct{ seed, publicKey, msg, signature string }{
	{
		"9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60",
		"d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a",
		"",
		"e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b",
	},
	{
		"4ccd089b28ff96da9db6c346ec114e0f5b8a319f35aba624da8cf6ed4fb8a6fb",
		"3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c",
		"72",
		"92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00",
	},
	{
		"c5aa8df43f9f837bedb7442f31dcb7b166d38535076f094b85ce3a2e0b4458f7",
		"fc51cd8e6218a1a38da47ed00230f0580816ed13ba3303ac5deb911548908025",
		"af82",
		"6291d657deec24024827e69c3abe01a30ce548a284743a445e3680d7db5ac3ac18ff9b538d16f290ae67f760984dc6594a7c15e9716ed28dc027beceea1ec40a",
	},
}

// zip215Vectors are signatures over the message "Zcash" with small-order A
// and R and s = 0. ZIP-215 accepts all four; a cofactorless verifier such as
// crypto/ed25519's Verify rejects all four. In order: A and R canonical, R
// non-canonical, A non-canonical, both non-canonical. scp_util's sign tests
// check the same vectors.
var zip215Vectors = []struct{ publicKey, signature string }{
	{
		"0100000000000000000000000000000000000000000000000000000000000000",
		"c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a0000000000000000000000000000000000000000000000000000000000000000",
	},
	{
		"0100000000000000000000000000000000000000000000000000000000000000",
		"edffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f0000000000000000000000000000000000000000000000000000000000000000",
	},
	{
		"edffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
		"01000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000",
	},
	{
		"edffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
		"edffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f0000000000000000000000000000000000000000000000000000000000000000",
	},
}

// rfc8032Test2Ed25519phSignature is RFC 8032 TEST 2's key and message signed
// as Ed25519ph (the message pre-hashed with SHA-512), the scheme chuckd and
// scpd used before switching to plain Ed25519.
const rfc8032Test2Ed25519phSignature = "ab9b4115731fa999280183209d73f33b0b68c04f5d495fb7e493ff36c660d73ec537aa7ff7a138cafc3e31d86a31c33a02b5d72e67676b584dd98754c9910a0a"

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ed25519PublicKey(t *testing.T, s string) proto.ValidatorPublicKey {
	t.Helper()
	publicKey := proto.ValidatorPublicKey{Scheme: proto.Ed25519}
	copy(publicKey.Ed25519()[:], mustHex(t, s))
	return publicKey
}

func TestSignBytesMatchesRFC8032Vectors(t *testing.T) {
	for i, v := range rfc8032Vectors {
		secretKey := proto.ValidatorSecretKey{Scheme: proto.Ed25519}
		copy(secretKey.Ed25519()[:32], mustHex(t, v.seed))
		copy(secretKey.Ed25519()[32:], mustHex(t, v.publicKey))
		signature := SignBytes(secretKey, mustHex(t, v.msg))
		if got := hex.EncodeToString(signature.Ed25519()[:]); got != v.signature {
			t.Errorf("vector %d: signature %s, want %s", i, got, v.signature)
		}
	}
}

func TestVerifyBytesAcceptsRFC8032Vectors(t *testing.T) {
	for i, v := range rfc8032Vectors {
		if !VerifyBytes(ed25519PublicKey(t, v.publicKey), mustHex(t, v.msg), mustHex(t, v.signature)) {
			t.Errorf("vector %d: rejected", i)
		}
	}
}

func TestVerifyBytesAppliesZIP215Rules(t *testing.T) {
	for i, v := range zip215Vectors {
		if !VerifyBytes(ed25519PublicKey(t, v.publicKey), []byte("Zcash"), mustHex(t, v.signature)) {
			t.Errorf("vector %d: rejected", i)
		}
	}
}

func TestVerifyBytesRejectsEd25519phSignatures(t *testing.T) {
	v := rfc8032Vectors[1]
	if VerifyBytes(ed25519PublicKey(t, v.publicKey), mustHex(t, v.msg), mustHex(t, rfc8032Test2Ed25519phSignature)) {
		t.Error("accepted an Ed25519ph signature")
	}
}
