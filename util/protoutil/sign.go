package protoutil

import (
	"crypto/ed25519"

	"github.com/hdevalence/ed25519consensus"
	"github.com/thruputchain/lib-go/libxdr"
	proto "github.com/thruputchain/thruput-protocol-go"
	"github.com/xdrpp/goxdr/xdr"
)

type Signatory interface {
	Signer() proto.ValidatorPublicInfo
	SignXdr(libxdr.XdrMarshaler, xdr.XdrType) proto.Signature
	VerifyXdr(m libxdr.XdrMarshaler, value xdr.XdrType, sig proto.Signature) bool
}

type signer struct {
	priv proto.ValidatorPrivateInfo
}

func SignerFromPrivate(priv proto.ValidatorPrivateInfo) Signatory {
	return &signer{priv: priv}
}

func (s *signer) Signer() proto.ValidatorPublicInfo {
	return s.priv.Public_info
}

func (s *signer) SignXdr(m libxdr.XdrMarshaler, value xdr.XdrType) proto.Signature {
	return SignXdr(m, s.priv.Secret_key, value)
}

func (s *signer) VerifyXdr(m libxdr.XdrMarshaler, value xdr.XdrType, sig proto.Signature) bool {
	return VerifyXdr(m, s.Signer().Public_key, value, sig)
}

// SignBytes signs msg with plain Ed25519 (RFC 8032, no pre-hash), the scheme
// scpd signs SCP envelopes with.
func SignBytes(secretKey proto.ValidatorSecretKey, msg []byte) proto.Signature {
	privKey := ed25519.PrivateKey(secretKey.Ed25519()[:])
	signatureBytes := ed25519.Sign(privKey, msg)

	var signature proto.Signature
	signature.Scheme = proto.Ed25519
	*signature.Ed25519() = proto.Ed25519Signature(signatureBytes)
	return signature
}

func SignXdr(m libxdr.XdrMarshaler, secretKey proto.ValidatorSecretKey, value xdr.XdrType) proto.Signature {
	bb := m.MarshalXdr(value)
	defer bb.Recycle()
	return SignBytes(secretKey, bb.Bytes())
}

// VerifyBytes verifies a plain Ed25519 signature under the ZIP-215 rules: the
// cofactored equation, with non-canonical point encodings accepted. scpd
// (ed25519-zebra) and hogd verify under the same rules, so every node accepts
// exactly the same signatures. crypto/ed25519's Verify is cofactorless and
// rejects some signatures ZIP-215 accepts, so it must not be used here.
func VerifyBytes(pubKey proto.ValidatorPublicKey, msg []byte, signature []byte) bool {
	if pubKey.Scheme != proto.Ed25519 {
		return false
	}
	return ed25519consensus.Verify(pubKey.Ed25519()[:], msg, signature)
}

func VerifyXdr(m libxdr.XdrMarshaler, pubKey proto.ValidatorPublicKey, value xdr.XdrType, sig proto.Signature) bool {
	if pubKey.Scheme != proto.Ed25519 || sig.Scheme != proto.Ed25519 {
		return false
	}
	sigBytes := *sig.Ed25519()
	bb := m.MarshalXdr(value)
	defer bb.Recycle()
	return VerifyBytes(pubKey, bb.Bytes(), sigBytes[:])
}
