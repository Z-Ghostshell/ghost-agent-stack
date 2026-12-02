package passwordbook

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/cloudflare/circl/hpke"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const SharingCryptoSuite = "HPKE-X25519-HKDF-SHA256-AES256GCM"
const SharingVersion = 1

var ErrSharingUnavailable = errors.New("password sharing unavailable")
var ErrInvalidSharing = errors.New("invalid password sharing request")
var sharingSuite = hpke.NewSuite(hpke.KEM_X25519_HKDF_SHA256, hpke.KDF_HKDF_SHA256, hpke.AEAD_AES256GCM)

// SourceContext is a complete immutable publication binding, not a path locator.
type SourceContext struct {
	ID            string `json:"id"`
	OwnerID       string `json:"owner_id"`
	TenantID      string `json:"tenant_id"`
	CollectionID  string `json:"collection_id"`
	BookID        string `json:"book_id"`
	EntryID       string `json:"entry_id"`
	Path          string `json:"path"`
	RevisionID    string `json:"revision_id"`
	SourceVersion string `json:"source_version"`
}
type SharingRecipient struct {
	KeyID                string `json:"key_id"`
	PublicKey            string `json:"public_key"`
	GrantID              string `json:"grant_id"`
	RecipientID          string `json:"recipient_id"`
	AuthorizationVersion string `json:"authorization_version"`
}
type SharingField struct {
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}
type SharingEnvelope struct {
	KeyID                string `json:"key_id"`
	GrantID              string `json:"grant_id"`
	RecipientID          string `json:"recipient_id"`
	AuthorizationVersion string `json:"authorization_version"`
	Enc                  string `json:"enc"`
	Ciphertext           string `json:"ciphertext"`
}

// Struct serialization is the sole AAD representation. Fixed field order and
// explicit domain separation prevent ambiguities and cross-protocol reuse.
func sharingFieldAAD(source SourceContext, field string) []byte {
	b, _ := json.Marshal(struct {
		Domain  string        `json:"domain"`
		Version int           `json:"version"`
		Suite   string        `json:"crypto_suite"`
		Source  SourceContext `json:"source"`
		Field   string        `json:"field"`
	}{"ghost-password-sharing-field", SharingVersion, SharingCryptoSuite, source, field})
	return b
}
func sharingEnvelopeAAD(source SourceContext, e SharingEnvelope) []byte {
	b, _ := json.Marshal(struct {
		Domain               string        `json:"domain"`
		Version              int           `json:"version"`
		Suite                string        `json:"crypto_suite"`
		Source               SourceContext `json:"source"`
		KeyID                string        `json:"key_id"`
		GrantID              string        `json:"grant_id"`
		RecipientID          string        `json:"recipient_id"`
		AuthorizationVersion string        `json:"authorization_version"`
	}{"ghost-password-sharing-envelope", SharingVersion, SharingCryptoSuite, source, e.KeyID, e.GrantID, e.RecipientID, e.AuthorizationVersion})
	return b
}
func sharingDecode(value string, size int) ([]byte, error) {
	if len(value) > 2<<20 {
		return nil, ErrInvalidSharing
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || (size > 0 && len(b) != size) || base64.RawURLEncoding.EncodeToString(b) != value {
		return nil, ErrInvalidSharing
	}
	return b, nil
}
func sharingEncode(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
func sealSharingField(key []byte, source SourceContext, field string, plain []byte) (SharingField, error) {
	ct, nonce, err := vaultcrypto.SealField(key, plain, sharingFieldAAD(source, field))
	if err != nil {
		return SharingField{}, ErrSharingUnavailable
	}
	return SharingField{Nonce: sharingEncode(nonce), Ciphertext: sharingEncode(ct)}, nil
}
func openSharingField(key []byte, source SourceContext, field string, sealed SharingField) ([]byte, error) {
	nonce, err := sharingDecode(sealed.Nonce, 12)
	if err != nil {
		return nil, err
	}
	ct, err := sharingDecode(sealed.Ciphertext, 0)
	if err != nil || len(ct) < 16 {
		return nil, ErrInvalidSharing
	}
	plain, err := vaultcrypto.OpenField(key, ct, nonce, sharingFieldAAD(source, field))
	if err != nil {
		return nil, ErrSharingUnavailable
	}
	return plain, nil
}
func wrapSharingKey(key []byte, source SourceContext, recipient SharingRecipient) (SharingEnvelope, error) {
	e := SharingEnvelope{KeyID: recipient.KeyID, GrantID: recipient.GrantID, RecipientID: recipient.RecipientID, AuthorizationVersion: recipient.AuthorizationVersion}
	pub, err := sharingDecode(recipient.PublicKey, 32)
	if err != nil {
		return e, err
	}
	pk, err := hpke.KEM_X25519_HKDF_SHA256.Scheme().UnmarshalBinaryPublicKey(pub)
	if err != nil {
		return e, ErrInvalidSharing
	}
	aad := sharingEnvelopeAAD(source, e)
	sender, err := sharingSuite.NewSender(pk, aad)
	if err != nil {
		return e, ErrSharingUnavailable
	}
	enc, sealer, err := sender.Setup(rand.Reader)
	if err != nil {
		return e, ErrSharingUnavailable
	}
	ct, err := sealer.Seal(key, aad)
	if err != nil {
		return e, ErrSharingUnavailable
	}
	e.Enc, e.Ciphertext = sharingEncode(enc), sharingEncode(ct)
	return e, nil
}
func unwrapSharingKey(private []byte, source SourceContext, e SharingEnvelope) ([]byte, error) {
	sk, err := hpke.KEM_X25519_HKDF_SHA256.Scheme().UnmarshalBinaryPrivateKey(private)
	if err != nil {
		return nil, ErrSharingUnavailable
	}
	enc, err := sharingDecode(e.Enc, 32)
	if err != nil {
		return nil, err
	}
	ct, err := sharingDecode(e.Ciphertext, 48)
	if err != nil {
		return nil, err
	}
	aad := sharingEnvelopeAAD(source, e)
	receiver, err := sharingSuite.NewReceiver(sk, aad)
	if err != nil {
		return nil, ErrSharingUnavailable
	}
	opener, err := receiver.Setup(enc)
	if err != nil {
		return nil, ErrSharingUnavailable
	}
	key, err := opener.Open(ct, aad)
	if err != nil || len(key) != vaultcrypto.KeyLen {
		vaultcrypto.Zero(key)
		return nil, ErrSharingUnavailable
	}
	return key, nil
}
